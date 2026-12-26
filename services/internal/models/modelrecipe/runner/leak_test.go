package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

// leakMarker is put into every error and reply the fakes give; no owner words may ever hold it.
const leakMarker = "Quokka leak marker zv connect refused by wombat"

// fault fails one call of one fake method: the nth call (from 1) of point, as an error or as a reply carrying the
// marker.
type fault struct {
	mu    sync.Mutex
	point string
	nth   int
	reply bool
	calls map[string]int
}

func (f *fault) hit(point string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[point]++
	return point == f.point && f.calls[point] == f.nth
}

func (f *fault) err(point string) error {
	if f.hit(point) && !f.reply {
		return errors.New(leakMarker)
	}
	return nil
}

type leakDB struct {
	*recipetest.DB
	f *fault
}

func (d leakDB) PutItem(ctx context.Context, in *dynamodb.PutItemInput, o ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if err := d.f.err("DynamoAPI.PutItem"); err != nil {
		return nil, err
	}
	return d.DB.PutItem(ctx, in, o...)
}

func (d leakDB) GetItem(ctx context.Context, in *dynamodb.GetItemInput, o ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if err := d.f.err("DynamoAPI.GetItem"); err != nil {
		return nil, err
	}
	return d.DB.GetItem(ctx, in, o...)
}

func (d leakDB) Query(ctx context.Context, in *dynamodb.QueryInput, o ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	if err := d.f.err("DynamoAPI.Query"); err != nil {
		return nil, err
	}
	return d.DB.Query(ctx, in, o...)
}

func (d leakDB) UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, o ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if err := d.f.err("DynamoAPI.UpdateItem"); err != nil {
		return nil, err
	}
	return d.DB.UpdateItem(ctx, in, o...)
}

func (d leakDB) DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, o ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	if err := d.f.err("DynamoAPI.DeleteItem"); err != nil {
		return nil, err
	}
	return d.DB.DeleteItem(ctx, in, o...)
}

type leakS3 struct {
	*recipetest.S3
	f *fault
}

func (o leakS3) PutObject(ctx context.Context, in *s3.PutObjectInput, opt ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	if err := o.f.err("ObjectAPI.PutObject"); err != nil {
		return nil, err
	}
	return o.S3.PutObject(ctx, in, opt...)
}

// GetObject as a reply carrying the marker gives the stored object with every string value the marker and every
// number 1e300 (valid JSON a typed reader still refuses), or the marker itself when the object is not JSON.
func (o leakS3) GetObject(ctx context.Context, in *s3.GetObjectInput, opt ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	hit := o.f.hit("ObjectAPI.GetObject")
	if hit && !o.f.reply {
		return nil, errors.New(leakMarker)
	}
	out, err := o.S3.GetObject(ctx, in, opt...)
	if !hit || err != nil {
		return out, err
	}
	raw, _ := io.ReadAll(out.Body)
	out.Body = io.NopCloser(bytes.NewReader(poisoned(raw)))
	return out, nil
}

// identity is the fields a stored object names itself by; a reply keeps them so a reader gets past its own checks
// and meets the marker in every other field.
var identity = map[string]bool{"contract": true, "block": true, "state": true, "kind": true, "source": true, "recipeId": true, "runId": true}

func poisoned(raw []byte) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return []byte(leakMarker)
	}
	out, _ := json.Marshal(poisonValue(v))
	return out
}

func poisonValue(v any) any {
	switch x := v.(type) {
	case string:
		return leakMarker
	case float64:
		return 1e300
	case map[string]any:
		for k, e := range x {
			if !identity[k] {
				x[k] = poisonValue(e)
			}
		}
	case []any:
		for i, e := range x {
			x[i] = poisonValue(e)
		}
	}
	return v
}

type leakSecrets struct {
	inner Secrets
	f     *fault
}

func (s leakSecrets) Ensure(ctx context.Context, id string) error {
	if err := s.f.err("Secrets.Ensure"); err != nil {
		return err
	}
	return s.inner.Ensure(ctx, id)
}

func (s leakSecrets) Read(ctx context.Context, id string) ([]byte, error) {
	if err := s.f.err("Secrets.Read"); err != nil {
		return nil, err
	}
	return s.inner.Read(ctx, id)
}

type leakMetrics struct {
	*recipetest.Metrics
	f *fault
}

func (m leakMetrics) PutMetricData(ctx context.Context, in *cloudwatch.PutMetricDataInput, o ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error) {
	if err := m.f.err("Metrics.PutMetricData"); err != nil {
		return nil, err
	}
	return m.Metrics.PutMetricData(ctx, in, o...)
}

func (m leakMetrics) PutMetricAlarm(ctx context.Context, in *cloudwatch.PutMetricAlarmInput, o ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricAlarmOutput, error) {
	if err := m.f.err("Metrics.PutMetricAlarm"); err != nil {
		return nil, err
	}
	return m.Metrics.PutMetricAlarm(ctx, in, o...)
}

// faultPoints is every method of every client interface the runner reads and every block handler's Run and Collect,
// read by reflection, so a new client method or a new handler joins the leak test by itself.
func faultPoints() []string {
	var out []string
	for _, iface := range []reflect.Type{reflect.TypeFor[mr.DynamoAPI](), reflect.TypeFor[ObjectAPI](), reflect.TypeFor[Secrets](), reflect.TypeFor[Metrics]()} {
		for i := range iface.NumMethod() {
			out = append(out, iface.Name()+"."+iface.Method(i).Name)
		}
	}
	for _, block := range slices.Sorted(maps.Keys(StubHandlers())) {
		out = append(out, "Handler."+block+".Run", "Handler."+block+".Collect")
	}
	return out
}

// leakHandlers is the stub handlers, each Run and Collect failing on its fault point.
func leakHandlers(f *fault) map[string]Handler {
	out := StubHandlers()
	for block, h := range out {
		run, collect := h.Run, h.Collect
		h.Run = func(ctx context.Context, in *BlockInput) (Output, error) {
			if err := f.err("Handler." + block + ".Run"); err != nil {
				return Output{}, err
			}
			return run(ctx, in)
		}
		if collect != nil {
			h.Collect = func(ctx context.Context, in *BlockInput) (Output, error) {
				if err := f.err("Handler." + block + ".Collect"); err != nil {
					return Output{}, err
				}
				return collect(ctx, in)
			}
		}
		out[block] = h
	}
	return out
}

type leakRig struct {
	*rig
	f    *fault
	errs []error
}

// newLeakRig is a runner whose every client is a fake behind the fault, with the fixture recipe live. The fault is
// armed only once the recipe is live.
func newLeakRig(t *testing.T, rec mr.Recipe, f *fault) *leakRig {
	t.Helper()
	off := &fault{calls: map[string]int{}}
	db, objects, metrics := recipetest.NewDB(), &recipetest.S3{}, &recipetest.Metrics{}
	store := mr.NewStore(leakDB{db, off}, leakS3{objects, off}, "state", "artifacts")
	secrets := leakSecrets{mr.NewArmSecrets(&recipetest.Secrets{Values: map[string]string{}}, "dev"), off}
	r := New(Deps{Store: store, Objects: leakS3{objects, off}, Bucket: "artifacts", Secrets: secrets, Metrics: leakMetrics{metrics, off}, Stage: "dev", Handlers: leakHandlers(off)})
	g := &leakRig{rig: &rig{r: r, store: store, objects: objects, metrics: metrics}, f: off}
	g.live(t, rec)
	if err := store.PutVersion(context.Background(), rec, mr.Version{Version: 2, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	off.point, off.nth, off.reply, off.calls = f.point, f.nth, f.reply, map[string]int{}
	return g
}

func (g *leakRig) handle(ctx context.Context, req Request) (Response, error) {
	res, err := g.r.Handle(ctx, req)
	if err != nil {
		g.errs = append(g.errs, err)
	}
	return res, err
}

// run drives one flow as the state machine does: start, then prepare, run and collect for each block, a park on a
// wait, and finish with the error a failed step gives, as the state machine's catch passes it.
func (g *leakRig) run(ctx context.Context, in mr.FlowInput, exec string) {
	start, err := g.handle(ctx, Request{Op: OpStart, Input: in, Execution: exec})
	if err != nil {
		g.finish(ctx, in, exec, err)
		return
	}
	carry := start.Carry
	for _, block := range start.Blocks[start.Start:] {
		res, err := g.handle(ctx, Request{Op: OpPrepare, Input: start.Input, Block: block, Carry: carry, Execution: exec})
		if err == nil && res.Kind != KindCarried {
			res, err = g.handle(ctx, Request{Op: OpRun, Input: start.Input, Block: block, Carry: carry, Execution: exec})
		}
		if err == nil && res.Waiting == "" {
			var col Response
			if col, err = g.handle(ctx, Request{Op: OpCollect, Input: start.Input, Block: block, Carry: res.Carry, Execution: exec}); err == nil {
				res.Carry = col.Carry
			}
		}
		if err != nil {
			g.finish(ctx, start.Input, exec, err)
			return
		}
		carry = res.Carry
		if res.Waiting != "" {
			_, _ = g.handle(ctx, Request{Op: OpPark, Input: start.Input, Block: block, Execution: exec, State: res.Waiting, Carry: carry})
			return
		}
	}
	_, _ = g.handle(ctx, Request{Op: OpFinish, Input: start.Input, Execution: exec, State: mr.RunPassed, Carry: carry})
}

func (g *leakRig) finish(ctx context.Context, in mr.FlowInput, exec string, err error) {
	le := AsLambdaError(err)
	cause, _ := json.Marshal(map[string]string{"errorMessage": le.Error(), "errorType": fmt.Sprintf("%T", err)})
	raw, _ := json.Marshal(map[string]string{"Error": "BlockPermanent", "Cause": string(cause)})
	_, _ = g.handle(ctx, Request{Op: OpFinish, Input: in, Execution: exec, State: mr.RunFailed, Error: raw})
}

// leakRuns are the runs a scenario drives: a train and a score run of the live version, and a train run of version
// 2, which waits for an Accept.
var leakRuns = []struct {
	id, flow string
	version  int
}{{"r-leak-train", mr.FlowTrain, 1}, {"r-leak-score", mr.FlowScore, 1}, {"r-leak-accept", mr.FlowTrain, 2}}

// scenario drives each leak run, then approves and resumes each parked run.
func (g *leakRig) scenario(ctx context.Context, rec mr.Recipe) {
	for _, lr := range leakRuns {
		flow := lr.flow
		in := scoreInput(rec, lr.id)
		in.Flow, in.RecipeVersion = flow, lr.version
		g.run(ctx, in, "exec-"+lr.id)
		if g.store.ApproveRun(ctx, rec.RecipeID, flow, in.RunID, "owner") != nil {
			continue
		}
		if next, err := g.store.ResumeInput(ctx, rec.RecipeID, flow, in.RunID, in.RunID+"-resume"); err == nil {
			g.run(ctx, next, "exec-"+flow+"-resume")
		}
	}
}

// built is CEAP's words of each failure the runner returned, as its code built them.
func (g *leakRig) built() []string {
	var out []string
	for _, err := range g.errs {
		out = append(out, builtWords(err))
	}
	return out
}

// stored is each run's stored error and block sentences: the owner words the boundary let through.
func (g *leakRig) stored(ctx context.Context, rec mr.Recipe) []string {
	var out []string
	for _, lr := range leakRuns {
		for _, id := range []string{lr.id, lr.id + "-resume"} {
			run, err := g.store.GetRun(ctx, rec.RecipeID, lr.flow, id)
			if err != nil {
				continue
			}
			out = append(out, run.Error)
			for _, b := range run.Blocks {
				out = append(out, b.Sentence)
			}
		}
	}
	return out
}

func fixtures(t *testing.T) []mr.Recipe {
	t.Helper()
	files, _ := filepath.Glob("../testdata/recipes/*.json")
	var out []mr.Recipe
	for _, f := range files {
		out = append(out, loadFixture(t, strings.TrimSuffix(filepath.Base(f), ".json")))
	}
	return out
}

// faultSpec is one fault to inject: the nth call of a fault point, as an error or as a reply.
type faultSpec struct {
	point string
	nth   int
	reply bool
}

// leakCheck records what one failure path left: the log and the lines the guard heard.
type leakCheck struct {
	log     bytes.Buffer
	guarded []string
}

// faults is every fault a clean run of the fixture can meet: each call of each fault point, as an error, and each
// S3 read also as a reply that carries the marker.
func faults(ctx context.Context, t *testing.T, rec mr.Recipe) []faultSpec {
	clean := newLeakRig(t, rec, &fault{})
	clean.scenario(ctx, rec)
	var out []faultSpec
	for _, point := range faultPoints() {
		for nth := 1; nth <= clean.f.calls[point]; nth++ {
			out = append(out, faultSpec{point: point, nth: nth})
			if point == "ObjectAPI.GetObject" {
				out = append(out, faultSpec{point: point, nth: nth, reply: true})
			}
		}
	}
	return out
}

// check drives one failure path and fails when the marker is in owner words, or a failure held it and no log did.
func (c *leakCheck) check(ctx context.Context, t *testing.T, rec mr.Recipe, f faultSpec) {
	c.log.Reset()
	c.guarded = nil
	g := newLeakRig(t, rec, &fault{point: f.point, nth: f.nth, reply: f.reply})
	g.scenario(ctx, rec)
	where := fmt.Sprintf("%s %s call %d (reply %v)", rec.RecipeID, f.point, f.nth, f.reply)
	for kind, words := range map[string][]string{"built": g.built(), "heard by the guard": c.guarded, "stored": g.stored(ctx, rec)} {
		for _, w := range words {
			if strings.Contains(w, "Quokka") {
				t.Errorf("%s: owner words %s hold the marker: %q", where, kind, w)
			}
		}
	}
	failed := slices.ContainsFunc(g.errs, func(e error) bool { return strings.Contains(rawText(e), "Quokka") })
	if failed && !strings.Contains(c.log.String(), "Quokka") {
		t.Errorf("%s: a failure held the marker and no log line did", where)
	}
}

func TestNoErrorOrReplyTextEverReachesOwnerWords(t *testing.T) {
	c := &leakCheck{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&c.log, nil)))
	defer slog.SetDefault(prev)
	plain.Unmatched = func(w string) { c.guarded = append(c.guarded, w) }
	defer func() { plain.Unmatched = nil }()
	ctx := context.Background()
	driven := 0
	for _, rec := range fixtures(t) {
		for _, f := range faults(ctx, t, rec) {
			c.check(ctx, t, rec, f)
			driven++
		}
	}
	if driven < 100 {
		t.Fatalf("only %d failure paths driven", driven)
	}
	t.Logf("%d failure paths driven", driven)
}

// builtWords is the owner words a failure's code built, before any read rule or guard: a CEAP failure's Words, a
// refusal's words, or CEAP's marked words of any other error.
func builtWords(err error) string {
	var p *BlockPermanent
	if errors.As(err, &p) {
		return p.Words
	}
	var rr *RunRefused
	if errors.As(err, &rr) {
		return rr.Words
	}
	if w, ok := plain.Owned(AsLambdaError(err).Error()); ok {
		return w
	}
	return ""
}

func rawText(err error) string {
	var p *BlockPermanent
	if errors.As(err, &p) {
		return p.RawText()
	}
	var rr *RunRefused
	if errors.As(err, &rr) {
		return rr.Cause + rr.Words
	}
	return err.Error()
}
