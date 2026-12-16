//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"testing"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"

	"github.com/quannh0308/ceap/services/internal/platform/client"
)

// orgCaller signs one person in and reads the API as them.
type orgCaller struct {
	api   string
	token string
}

func signInAs(ctx context.Context, t *testing.T, stage string, u smokeUser) orgCaller {
	t.Helper()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(cfg), stage)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := client.SignIn(ctx, cip.NewFromConfig(cfg), u, endpoint.ClientID)
	if err != nil {
		t.Fatalf("sign in %s: %s", u.email, client.ErrorType(err))
	}
	return orgCaller{api: endpoint.APIURL, token: tokens.IDToken}
}

func (c orgCaller) get(t *testing.T, path string) (status int, body []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.api+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

// paysimPaths are the named case: the dataset, its personal findings, its brain, each model with a version, and its memo.
func paysimPaths(t *testing.T, admin orgCaller, family string) []string {
	t.Helper()
	paths := []string{"/datasets/" + family, "/datasets/" + family + "/insights", "/datasets/" + family + "/brain"}
	status, body := admin.get(t, "/datasets/"+family+"/brain")
	var brain struct {
		Models []struct {
			Name    string `json:"name"`
			Version *int   `json:"version"`
		} `json:"models"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &brain) != nil {
		t.Fatalf("admin reads the %s brain: %d %s", family, status, body)
	}
	for _, m := range brain.Models {
		if m.Version == nil {
			continue
		}
		paths = append(paths, fmt.Sprintf("/models/%s@%s/health", m.Name, family))
	}
	if memo := os.Getenv("CEAP_SMOKE_ORG_MEMO"); memo != "" {
		paths = append(paths, "/memos/"+memo)
	}
	return paths
}

type listedDataset struct {
	ID string `json:"id"`
}

// TestOrgIsolation reads one dataset outside a team scientist's reach as a root admin and as the scientist.
func TestOrgIsolation(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	if os.Getenv("CEAP_SMOKE_SCIENTIST_EMAIL") == "" {
		t.Skip("CEAP_SMOKE_SCIENTIST_EMAIL is not set: a scientist of a team outside the dataset's unit")
	}
	family := os.Getenv("CEAP_SMOKE_ORG_DATASET")
	if family == "" {
		family = "paysim"
	}
	admin := signInAs(ctx, t, stage, smokeUser{email: requireEnv(t, "CEAP_SMOKE_EMAIL"), password: requireEnv(t, "CEAP_SMOKE_PASSWORD")})
	scientist := signInAs(ctx, t, stage, smokeUser{email: requireEnv(t, "CEAP_SMOKE_SCIENTIST_EMAIL"), password: requireEnv(t, "CEAP_SMOKE_SCIENTIST_PASSWORD")})
	for _, path := range paysimPaths(t, admin, family) {
		if status, body := admin.get(t, path); status != http.StatusOK {
			t.Errorf("admin %s: %d %s", path, status, body)
		}
		if status, body := scientist.get(t, path); status != http.StatusNotFound {
			t.Errorf("scientist %s: %d %s", path, status, body)
		}
	}
	status, body := scientist.get(t, "/datasets")
	var list struct {
		Items []listedDataset `json:"items"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &list) != nil {
		t.Fatalf("scientist lists datasets: %d %s", status, body)
	}
	if slices.ContainsFunc(list.Items, func(d listedDataset) bool { return d.ID == family }) {
		t.Errorf("the scientist's dataset list holds %s", family)
	}
}
