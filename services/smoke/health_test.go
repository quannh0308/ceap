//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"os"
	"testing"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"

	"github.com/quannh0308/ceap/services/internal/platform/client"
)

type smokeUser struct {
	email    string
	password string
}

func (u smokeUser) ReadLine(string) (string, error)   { return u.email, nil }
func (u smokeUser) ReadSecret(string) (string, error) { return u.password, nil }

func requireEnv(t *testing.T, key string) string {
	t.Helper()
	value := os.Getenv(key)
	if value == "" {
		t.Fatalf("%s is required", key)
	}
	return value
}

func TestHealth(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	user := smokeUser{email: requireEnv(t, "CEAP_SMOKE_EMAIL"), password: requireEnv(t, "CEAP_SMOKE_PASSWORD")}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(cfg), stage)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := client.SignIn(ctx, cip.NewFromConfig(cfg), user, endpoint.ClientID)
	if err != nil {
		t.Fatalf("sign in: %s", client.ErrorType(err))
	}
	health, err := client.FetchHealth(ctx, http.DefaultClient, endpoint.APIURL, tokens.IDToken)
	if err != nil {
		t.Fatal(err)
	}
	if health.Status != "ok" || health.Stage != stage {
		t.Fatalf("health = %+v, want ok on %s", health, stage)
	}
	expectUnauthorized(t, endpoint.APIURL+"/health")
}

func expectUnauthorized(t *testing.T, url string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /health without a token = %d, want 401", resp.StatusCode)
	}
}
