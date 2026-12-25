package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

var rawInReply = regexp.MustCompile(`arn:aws|\b\d{12}\b|/tmp/|s3://|RequestID|Request ID|HostID|Exception|[A-Z][a-z]+Error\b|SdkResponseMetadata|\(Service: |Error Code:|NoneType|RECIPE#`)

// storedDump is a train block output as a job wrote it before the read rule: a candidate whose reason is the whole
// SageMaker DescribeTrainingJob reply, another with Java SDK text, and a judge sentence that quotes both.
const storedDump = `{"block":"train","state":"failed","error":{"kind":"permanent","words":"permanent: the block job wrote no output: operation error S3: GetObject, https response error StatusCode: 403, RequestID: TT5R, api error AccessDenied: User: arn:aws:sts::592791080864:assumed-role/ceap-dev-glue/x"},
"sentence":"No candidate passed. own-fit on sagemaker: Rate exceeded (Service: AmazonSageMaker; Status Code: 400; Error Code: ThrottlingException; Request ID: 9f; Proxy: null)",
"data":{"sentence":"Read s3://ceap-dev-artifacts-592791080864/sagemaker/x/manifest.json","candidates":[
 {"id":"app","status":"failed","reason":"{\"SdkResponseMetadata\":null,\"TrainingJobArn\":\"arn:aws:sagemaker:us-east-1:592791080864:training-job/x\",\"FailureReason\":\"AlgorithmError: , exit code: 1\",\"OutputDataConfig\":{\"KmsKeyId\":\"arn:aws:kms:us-east-1:592791080864:key/abc\"}}"},
 {"id":"xgb","status":"failed","reason":"FileNotFoundError: [Errno 2] No such file or directory: '/tmp/glue-job-1/card.json'"}]}}`

func TestABlockOutputReachesTheOwnerOnlyThroughTheReadRule(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RunID: "r-1", RecipeVersion: 1}
	g.create(t)
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	g.s3.Objects = map[string]string{"executions/r-1/train/output.json": storedDump}
	if err := g.store.SetBlock(ctx, in, mr.BlockTrain, mr.BlockState{State: "failed", OutputKey: "executions/r-1/train/output.json"}); err != nil {
		t.Fatal(err)
	}
	code, body := serve(t, g.s.deps, http.MethodGet, "/families/shop_orders/recipes/shop-repeat/runs/r-1/blocks/train", "")
	raw, _ := json.Marshal(body)
	if code != http.StatusOK || rawInReply.Match(raw) {
		t.Fatalf("%d %s", code, rawInReply.FindAllString(string(raw), -1))
	}
	if !strings.Contains(string(raw), "own-fit on sagemaker: AWS asked CEAP to slow down") || !strings.Contains(string(raw), "the block job wrote no output: access was denied") {
		t.Fatalf("the owner's words were lost: %s", raw)
	}
}

// TestEveryReplyGoesThroughTheOwnerWordsRule: the rule wraps the whole handler, so a route added later passes
// through it too; this test fails if NewHandler stops wrapping, by a reply of a route no other test names.
func TestEveryReplyGoesThroughTheOwnerWordsRule(t *testing.T) {
	g := newRecipeRig()
	code, body := serve(t, g.s.deps, http.MethodGet, "/families/shop_orders/recipes/no-such/runs/r-9/blocks/train", "")
	raw, _ := json.Marshal(body)
	if code != http.StatusNotFound || rawInReply.Match(raw) {
		t.Fatalf("%d %s", code, raw)
	}
	doc := OwnerWords(map[string]any{"rows": []any{map[string]any{"why": "permanent: a: ClientError: An error occurred (AccessDenied) arn:aws:iam::592791080864:role/x"}}, "name": "arn:aws:keep"})
	out, _ := json.Marshal(doc)
	if strings.Contains(string(out), "iam::") || !strings.Contains(string(out), "arn:aws:keep") {
		t.Fatalf("the rule missed an owner field or changed a data field: %s", out)
	}
}

type rawOutputs struct{}

func (rawOutputs) ReadOutput(_ context.Context, key string) ([]byte, error) {
	return nil, fmt.Errorf("read %s: operation error S3: GetObject, https response error StatusCode: 404, RequestID: TT5R, api error NoSuchKey: %w", key, mr.ErrNotFound)
}

// TestTheHandlerAppliesTheReadRuleToAReplyNoHandlerScrubbed fails when NewHandler stops wrapping replies in
// withOwnerWords: the 404 below is worded by the error mapper from a raw read error, and no handler scrubs it.
func TestTheHandlerAppliesTheReadRuleToAReplyNoHandlerScrubbed(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RunID: "r-2", RecipeVersion: 1}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.SetBlock(ctx, in, mr.BlockTrain, mr.BlockState{State: "failed", OutputKey: "executions/r-2/train/output.json"}); err != nil {
		t.Fatal(err)
	}
	deps := g.s.deps
	deps.Recipes.Outputs = rawOutputs{}
	code, body := serve(t, deps, http.MethodGet, "/families/shop_orders/recipes/shop-repeat/runs/r-2/blocks/train", "")
	raw, _ := json.Marshal(body)
	if code != http.StatusNotFound || rawInReply.Match(raw) || strings.Contains(string(raw), "executions/") || strings.Contains(string(raw), "NoSuchKey") {
		t.Fatalf("%d %s", code, raw)
	}
}

// TestARefusalTheReplyScrubsIsLoggedRawFirst: a 4xx whose message the read rule changes is written raw to the log
// with its path, so the details the owner is pointed to exist; a refusal already in clean words is not logged.
func TestARefusalTheReplyScrubsIsLoggedRawFirst(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/families/shop_orders/recipes/no-such", http.NoBody)
	writeError(rec, req, fmt.Errorf("recipe no-such: RECIPE#no-such/VERSION#000001: %w", mr.ErrNotFound))
	if rec.Code != http.StatusNotFound || !strings.Contains(buf.String(), "RECIPE#no-such/VERSION#000001") || !strings.Contains(buf.String(), "/recipes/no-such") {
		t.Fatalf("the raw refusal was not logged: %d %s", rec.Code, buf.String())
	}
	buf.Reset()
	writeError(rec, req, fmt.Errorf("block train of run r-9: %w", mr.ErrNotFound))
	if buf.Len() != 0 {
		t.Fatalf("a clean refusal was logged: %s", buf.String())
	}
}
