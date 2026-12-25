package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sagemakerruntime"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/endpointcall"
)

const endpointManifest = `app: owner-score
version: 1.0.0
publisher: owner
summary: Scores through the owner's endpoint.
contract: 2
provides:
  blocks:
    - block: score
      purposes: [classify, rank]
      runtime: sagemaker-endpoint
      sagemaker: {endpoint: %s}
      cost: {rowsPerWorkerSecond: 2000}
`

// ownerEndpoint answers like an owner's endpoint; shape turns the rows it got into a reply.
type ownerEndpoint struct {
	shape func(rows []map[string]any) any
	err   error
	calls int
}

func (o *ownerEndpoint) InvokeEndpoint(_ context.Context, in *sagemakerruntime.InvokeEndpointInput, _ ...func(*sagemakerruntime.Options)) (*sagemakerruntime.InvokeEndpointOutput, error) {
	o.calls++
	if o.err != nil {
		return nil, o.err
	}
	var req struct {
		Rows []map[string]any `json:"rows"`
	}
	_ = json.Unmarshal(in.Body, &req)
	body, _ := json.Marshal(o.shape(req.Rows))
	return &sagemakerruntime.InvokeEndpointOutput{Body: body}, nil
}

func rightShape(rows []map[string]any) any {
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{endpointcall.HashedKey: r[endpointcall.HashedKey], "score": 0.3})
	}
	return map[string]any{"scores": out}
}

func outOfRange(rows []map[string]any) any {
	r := rightShape(rows).(map[string]any)
	r["scores"].([]map[string]any)[0]["score"] = 3.0
	return r
}

func bareList(rows []map[string]any) any { return make([]float64, len(rows)) }

func endpointBundle(t *testing.T, endpoint string) []byte {
	t.Helper()
	return zipOf(t, map[string]string{"app.yaml": strings.ReplaceAll(endpointManifest, "%s", endpoint)})
}

func upload(g recipeRig, raw []byte) (gen.UploadFamilyAppResponseObject, error) {
	return g.s.UploadFamilyApp(context.Background(), gen.UploadFamilyAppRequestObject{Id: "shop_orders", Body: bytes.NewReader(raw)})
}

func TestAnUploadRunsTheEndpointContractCallFirst(t *testing.T) {
	cases := map[string]*ownerEndpoint{
		"replied in the wrong shape": {shape: bareList},
		"did not answer":             {err: errors.New("ValidationError: Could not find endpoint")},
		"chance between 0 and 1":     {shape: outOfRange},
	}
	for want, ep := range cases {
		g := newRecipeRig()
		objects := &bundleObjects{puts: map[string][]byte{}}
		g.s.deps.PinObjects = objects
		restore := endpointcall.SetDefault(ep)
		_, err := upload(g, endpointBundle(t, "owner-model"))
		restore()
		var fe *dataset.FieldError
		if !errors.As(err, &fe) || !strings.Contains(fe.Reason, want) || ep.calls != 1 || len(objects.puts) != 0 {
			t.Errorf("%s: err = %v, calls = %d, stored %d", want, err, ep.calls, len(objects.puts))
		}
	}
	g := newRecipeRig()
	g.s.deps.PinObjects = &bundleObjects{puts: map[string][]byte{}}
	ep := &ownerEndpoint{shape: rightShape}
	defer endpointcall.SetDefault(ep)()
	if out, err := upload(g, endpointBundle(t, "owner-model")); err != nil || ep.calls != 1 {
		t.Fatalf("a right endpoint: %+v %v", out, err)
	}
}

func TestAnUploadRefusesCEAPEndpointsInAnyCase(t *testing.T) {
	ep := &ownerEndpoint{shape: rightShape}
	defer endpointcall.SetDefault(ep)()
	for _, name := range []string{"ceap-dev-scorer", "CEAP-dev-scorer", "Ceap-x", "' ceap-dev'", "arn:aws:sagemaker:us-east-1:111122223333:endpoint/ceap-dev"} {
		refusedBundle(t, endpointBundle(t, name), "sagemaker.endpoint")
	}
	if ep.calls != 0 {
		t.Fatalf("a CEAP endpoint was called %d times", ep.calls)
	}
}

func TestSavingARecipeWithAnEndpointAppRunsTheContractCall(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	objects := &bundleObjects{puts: map[string][]byte{}}
	g.s.deps.PinObjects = objects
	sha := strings.Repeat("cd", 32)
	record, _ := json.Marshal(app.BlockBundle{App: "owner-score", Version: "1.0.0", SHA256: sha, Family: "shop_orders", Blocks: []app.BlockApp{{
		Block: "score", Purposes: []string{"classify", "rank"}, Runtime: app.RuntimeSageMakerEndpoint, SageMaker: &app.SageMakerBlock{Endpoint: "owner-model"}}}})
	objects.puts[app.BundleRecordKey("owner-score", sha)] = record
	source := gen.RecipeBlockProposalSource("code")
	ref := gen.RecipeAppRef{App: "owner-score", Sha256: sha}
	propose := func() gen.ProposeRecipeBlock200JSONResponse {
		out, err := g.s.ProposeRecipeBlock(context.Background(), gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: "shop-repeat", Block: "score",
			Body: &gen.RecipeBlockProposal{Source: &source, App: &ref}})
		saved, ok := out.(gen.ProposeRecipeBlock200JSONResponse)
		if err != nil || !ok {
			t.Fatalf("%+v %v", out, err)
		}
		return saved
	}
	bad := &ownerEndpoint{shape: bareList}
	restore := endpointcall.SetDefault(bad)
	saved := propose()
	restore()
	if saved.Saved || len(saved.Problems) != 1 || !strings.Contains(saved.Problems[0].Reason, "failed its contract call") ||
		!strings.Contains(saved.Problems[0].Reason, "wrong shape") || bad.calls != 1 {
		t.Fatalf("a wrong-shape endpoint app was attached: %+v, calls %d", saved, bad.calls)
	}
	good := &ownerEndpoint{shape: rightShape}
	defer endpointcall.SetDefault(good)()
	if saved := propose(); !saved.Saved || good.calls != 1 {
		t.Fatalf("a right endpoint app was not attached: %+v", saved)
	}
}

func TestASaveNamingAnAppNotUploadedToTheFamilyIsRefused(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	objects := &bundleObjects{puts: map[string][]byte{}}
	g.s.deps.PinObjects = objects
	sha := strings.Repeat("ef", 32)
	record, _ := json.Marshal(app.BlockBundle{App: "owner-score", Version: "1.0.0", SHA256: sha, Family: "other_family", Blocks: []app.BlockApp{{
		Block: "score", Purposes: []string{"classify", "rank"}, Runtime: app.RuntimeSageMakerEndpoint, SageMaker: &app.SageMakerBlock{Endpoint: "owner-model"}}}})
	objects.puts[app.BundleFamilyKey("owner-score", sha, "other_family")] = record
	ep := &ownerEndpoint{shape: rightShape}
	defer endpointcall.SetDefault(ep)()
	source := gen.RecipeBlockProposalSource("code")
	ref := gen.RecipeAppRef{App: "owner-score", Sha256: sha}
	out, err := g.s.ProposeRecipeBlock(context.Background(), gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: "shop-repeat", Block: "score",
		Body: &gen.RecipeBlockProposal{Source: &source, App: &ref}})
	saved, _ := out.(gen.ProposeRecipeBlock200JSONResponse)
	if err != nil || saved.Saved || len(saved.Problems) != 1 || !strings.Contains(saved.Problems[0].Reason, "was not uploaded to shop_orders") || ep.calls != 0 {
		t.Fatalf("a cross-family app was attached: %+v %v, calls %d", saved, err, ep.calls)
	}
}

func TestAnAppIDMayNotStartWithCEAP(t *testing.T) {
	for _, id := range []string{"ceap-x", "ceap-scores"} {
		manifest := strings.Replace(strings.ReplaceAll(selectManifest, "%s", "select"), "app: top-select", "app: "+id, 1)
		refusedBundle(t, zipOf(t, map[string]string{"app.yaml": manifest, "select/job.py": "def run(rows, ctx):\n    return rows\n"}), "must not start with ceap-")
	}
}

func TestASaveListsTheAppProblemBesideTheOtherProblems(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	g.s.deps.PinObjects = &bundleObjects{puts: map[string][]byte{}}
	source := gen.RecipeBlockProposalSource("code")
	ref := gen.RecipeAppRef{App: "top-select", Sha256: strings.Repeat("12", 32)}
	settings := map[string]any{"rule": "no-such-rule"}
	out, err := g.s.ProposeRecipeBlock(context.Background(), gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: "shop-repeat", Block: "select",
		Body: &gen.RecipeBlockProposal{Source: &source, App: &ref, Settings: &settings}})
	saved, _ := out.(gen.ProposeRecipeBlock200JSONResponse)
	if err != nil || saved.Saved || len(saved.Problems) < 2 {
		t.Fatalf("one answer should list both problems: %+v %v", saved, err)
	}
	var appHit, other bool
	for _, p := range saved.Problems {
		appHit = appHit || strings.Contains(p.Reason, "was not uploaded to shop_orders")
		other = other || !strings.Contains(p.Reason, "was not uploaded")
	}
	if !appHit || !other {
		t.Fatalf("problems = %+v", saved.Problems)
	}
}
