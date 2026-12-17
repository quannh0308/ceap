//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const smokeDataset = "smoke_retail"

var retailFixture = filepath.Join("..", "..", "fixtures", "online_retail.csv")

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func signInAPI(ctx context.Context, t *testing.T) *client.API {
	t.Helper()
	endpoint, tokens := signInSmoke(ctx, t)
	api, err := client.NewAPI(http.DefaultClient, endpoint.APIURL, tokens.IDToken)
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func signInSmoke(ctx context.Context, t *testing.T) (client.Endpoint, client.Tokens) {
	t.Helper()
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
	return endpoint, tokens
}

func uploadFixture(ctx context.Context, t *testing.T, api *client.API, id, path string) gen.Dataset {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	reg := gen.DatasetRegistration{Id: id, Format: gen.Csv, FileName: filepath.Base(path)}
	registered, err := api.RegisterDataset(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.UploadFile(ctx, http.DefaultClient, *registered.Upload, reg.FileName, file, info.Size()); err != nil {
		t.Fatal(err)
	}
	fetch := func(ctx context.Context) (gen.Dataset, error) { return api.FetchDataset(ctx, id) }
	d, err := client.WaitForDataset(ctx, fetch, wallClock{}, client.WaitLimit)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestUploadRetailFixture(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	d := uploadFixture(ctx, t, api, smokeDataset, retailFixture)
	if d.Status != gen.READY || d.RowCount != 3000 || d.ColumnCount != 8 {
		t.Fatalf("dataset = %+v, want READY with 3000 rows and 8 columns", d)
	}
	profile, err := api.FetchDatasetProfile(ctx, smokeDataset)
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Columns) != 8 {
		t.Fatalf("profile has %d columns, want 8", len(profile.Columns))
	}
	for _, column := range profile.Columns {
		if column.RowCount != 3000 || column.NullCount+column.NonNullCount != column.RowCount {
			t.Fatalf("column %s counts = %+v, want 3000 rows", column.Name, column)
		}
	}
}
