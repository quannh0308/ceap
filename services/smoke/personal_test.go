//go:build smoke

package smoke

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

const iamEndpoint = "https://iam.amazonaws.com/"

type simulation struct {
	Results []struct {
		Action   string `xml:"EvalActionName"`
		Resource string `xml:"EvalResourceName"`
		Decision string `xml:"EvalDecision"`
	} `xml:"SimulatePrincipalPolicyResult>EvaluationResults>member"`
}

func simulate(ctx context.Context, cfg aws.Config, role string, actions, resources []string) (simulation, error) {
	form := url.Values{"Action": {"SimulatePrincipalPolicy"}, "Version": {"2010-05-08"}, "PolicySourceArn": {role}}
	for i, a := range actions {
		form.Set(fmt.Sprintf("ActionNames.member.%d", i+1), a)
	}
	for i, r := range resources {
		form.Set(fmt.Sprintf("ResourceArns.member.%d", i+1), r)
	}
	body := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, iamEndpoint, strings.NewReader(body))
	if err != nil {
		return simulation{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return simulation{}, err
	}
	sum := sha256.Sum256([]byte(body))
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), "iam", "us-east-1", time.Now()); err != nil {
		return simulation{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return simulation{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		return simulation{}, fmt.Errorf("simulate %s: %d %s", role, resp.StatusCode, raw)
	}
	var out simulation
	err = xml.Unmarshal(raw, &out)
	return out, err
}

func TestOnlyTheIngestRoleReadsPersonalData(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	account := requireEnv(t, "CEAP_SMOKE_ACCOUNT")
	bucket := fmt.Sprintf("arn:aws:s3tables:%s:%s:bucket/ceap-%s-personal", cfg.Region, account, stage)
	catalog := fmt.Sprintf("arn:aws:glue:%s:%s:table/s3tablescatalog/ceap-%s-personal/ceap/ds_probe", cfg.Region, account, stage)
	found, err := secretsmanager.NewFromConfig(cfg).DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: aws.String("ceap/" + stage + "/personal-key")})
	if err != nil {
		t.Fatal(err)
	}
	secret := aws.ToString(found.ARN)
	checks := []struct{ action, resource string }{
		{"s3tables:GetTableData", bucket + "/table/probe"},
		{"glue:GetTable", catalog},
		{"secretsmanager:GetSecretValue", secret},
	}
	readers := []string{"worker", "agent", "api", "mcp", "proposer", "arbiter", "glue", "anomaly", "scorer"}
	for _, name := range append(readers, "glue-ingest", "executor") {
		role := fmt.Sprintf("arn:aws:iam::%s:role/ceap-%s-%s-%s", account, stage, name, cfg.Region)
		for _, c := range checks {
			want := wantDecision(name, c.action)
			time.Sleep(time.Second)
			got, err := simulate(ctx, cfg, role, []string{c.action}, []string{c.resource})
			if err != nil {
				t.Fatal(err)
			}
			decision := findDecision(got, c.action, c.resource)
			if decision != want {
				t.Errorf("%s %s: %s, want %s", name, c.action, decision, want)
			}
			t.Logf("%s %s on the personal bucket: %s", name, c.action, decision)
		}
	}
}

func wantDecision(role, action string) string {
	if role == "glue-ingest" || (role == "executor" && action != "secretsmanager:GetSecretValue") {
		return "allowed"
	}
	return "implicitDeny"
}

func findDecision(s simulation, action, resource string) string {
	for _, r := range s.Results {
		if r.Action == action && r.Resource == resource {
			return r.Decision
		}
	}
	return "missing"
}
