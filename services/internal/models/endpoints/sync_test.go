package endpoints

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/smapi"
)

type fakeEndpoint struct {
	status, config, pending string
	instances               int
}

// fakeAWS is SageMaker, Application Auto Scaling and CloudWatch alarms in memory.
type fakeAWS struct {
	endpoints map[string]*fakeEndpoint
	configs   map[string]string
	models    map[string]bool
	alarms    map[string]bool
	scaled    map[string]int
	tags      map[string]string
	failTags  string
	failOp    string
	failName  string
	pageSize  int            // with N > 0, every list answers N items a page and a NextToken
	fail      map[string]int // calls to fail: 0 fails every call of the op, N only its Nth call
	count     map[string]int
	injected  []string // every error the fake returned on purpose
	updates   []map[string]any
	calls     []string
}

func newFake() *fakeAWS {
	return &fakeAWS{endpoints: map[string]*fakeEndpoint{}, configs: map[string]string{}, models: map[string]bool{}, alarms: map[string]bool{}, scaled: map[string]int{}, tags: map[string]string{}}
}

func asMap(in any) map[string]any {
	raw, _ := json.Marshal(in)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func fill(out, v any) error {
	if out == nil {
		return nil
	}
	raw, _ := json.Marshal(v)
	return json.Unmarshal(raw, out)
}

func notFound(what string) error {
	return &smapi.Error{Type: "ValidationException", Message: "Could not find " + what}
}

func (f *fakeAWS) Call(_ context.Context, op string, in, out any) error {
	f.calls = append(f.calls, op)
	m := asMap(in)
	if f.count == nil {
		f.count = map[string]int{}
	}
	f.count[op]++
	if nth, ok := f.fail[op]; op == f.failOp || (ok && (nth == 0 || nth == f.count[op])) {
		msg := "ThrottlingException: " + op + " " + carried(m) + " rate exceeded"
		f.injected = append(f.injected, msg)
		return errors.New(msg)
	}
	if name := carried(m); strings.HasPrefix(op, "Delete") && name != "" && slices.Contains(strings.Split(f.failName, ","), name) {
		return errors.New("ResourceInUse: " + name)
	}
	if done, err := f.endpointCall(op, m, out); done {
		return err
	}
	return f.otherCall(op, m, out)
}

func named[V any](m map[string]V, field, arnField string) []map[string]string {
	var list []map[string]string
	for _, n := range slices.Sorted(maps.Keys(m)) {
		list = append(list, map[string]string{field: n, arnField: "arn:" + n})
	}
	return list
}

// page answers one page of a list: from the NextToken the call carried, at most pageSize items, and the next token.
func (f *fakeAWS) page(out any, m map[string]any, field string, list []map[string]string) error {
	from, _ := strconv.Atoi(text(m, "NextToken"))
	if f.pageSize <= 0 || from+f.pageSize >= len(list) {
		return fill(out, map[string]any{field: list[min(from, len(list)):]})
	}
	return fill(out, map[string]any{field: list[from : from+f.pageSize], "NextToken": strconv.Itoa(from + f.pageSize)})
}

// carried names what a call is about: the config, model or endpoint it names, or the alarms it deletes.
func carried(m map[string]any) string {
	for _, k := range []string{"EndpointConfigName", "ModelName", "EndpointName"} {
		if v := text(m, k); v != "" {
			return v
		}
	}
	if names, ok := m["AlarmNames"].([]any); ok {
		parts := make([]string, len(names))
		for i, n := range names {
			parts[i], _ = n.(string)
		}
		return strings.Join(parts, ",")
	}
	return ""
}

// tag keeps the recipe tag a create call carried.
func (f *fakeAWS) tag(name string, m map[string]any) {
	tags, _ := m["Tags"].([]any)
	for _, t := range tags {
		if kv, _ := t.(map[string]any); kv["Key"] == TagRecipe {
			f.tags[name], _ = kv["Value"].(string)
		}
	}
}

func text(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func (f *fakeAWS) endpointCall(op string, m map[string]any, out any) (bool, error) {
	str := func(k string) string { return text(m, k) }
	switch op {
	case "DescribeEndpoint":
		e := f.endpoints[str("EndpointName")]
		if e == nil {
			return true, notFound("endpoint")
		}
		return true, fill(out, map[string]any{"EndpointArn": "arn:aws:sagemaker:r:a:endpoint/" + str("EndpointName"), "EndpointStatus": e.status,
			"EndpointConfigName": e.config, "ProductionVariants": []map[string]any{{"VariantName": f.configs[e.config], "CurrentInstanceCount": e.instances}}})
	case "DescribeEndpointConfig":
		return true, fill(out, map[string]any{"ProductionVariants": []map[string]any{{"InstanceType": Instance}}})
	case "DescribeTrainingJob":
		return true, fill(out, map[string]any{"RoleArn": "arn:role/fam", "ModelArtifacts": map[string]string{"S3ModelArtifacts": "s3://b/model.tar.gz"}})
	case "CreateModel":
		f.models[str("ModelName")] = true
		f.tag(str("ModelName"), m)
	case "CreateEndpointConfig":
		v := m["ProductionVariants"].([]any)[0].(map[string]any)
		f.configs[str("EndpointConfigName")] = v["VariantName"].(string)
		f.tag(str("EndpointConfigName"), m)
	case "CreateEndpoint":
		f.endpoints[str("EndpointName")] = &fakeEndpoint{status: "Creating", pending: str("EndpointConfigName"), instances: 1}
	case "UpdateEndpoint":
		e := f.endpoints[str("EndpointName")]
		e.status, e.pending = "Updating", str("EndpointConfigName")
		f.updates = append(f.updates, m)
	case "DeleteEndpoint":
		if f.endpoints[str("EndpointName")] == nil {
			return true, notFound("endpoint")
		}
		delete(f.endpoints, str("EndpointName"))
	default:
		return false, nil
	}
	return true, nil
}

// listCall answers the fake's list and tag reads.
func (f *fakeAWS) listCall(op string, m map[string]any, out any) (bool, error) {
	switch op {
	case "ListEndpoints":
		var list []map[string]string
		for n := range f.endpoints {
			list = append(list, map[string]string{"EndpointName": n})
		}
		return true, fill(out, map[string]any{"Endpoints": list})
	case "ListEndpointConfigs":
		return true, f.page(out, m, "EndpointConfigs", named(f.configs, "EndpointConfigName", "EndpointConfigArn"))
	case "ListModels":
		return true, f.page(out, m, "Models", named(f.models, "ModelName", "ModelArn"))
	case "DescribeAlarms":
		return true, f.page(out, m, "MetricAlarms", named(f.alarms, "AlarmName", "AlarmArn"))
	case "ListTags", "ListTagsForResource":
		name := strings.TrimPrefix(text(m, "ResourceArn")+text(m, "ResourceARN"), "arn:")
		if name == f.failTags {
			return true, errors.New("ThrottlingException: rate exceeded")
		}
		var tags []map[string]string
		if id, ok := f.tags[name]; ok {
			tags = append(tags, map[string]string{"Key": TagRecipe, "Value": id})
		}
		return true, fill(out, map[string]any{"Tags": tags})
	case "DescribeScalableTargets":
		var list []map[string]string
		for id := range f.scaled {
			list = append(list, map[string]string{"ResourceId": id, "ScalableDimension": "sagemaker:variant:DesiredInstanceCount"})
		}
		return true, fill(out, map[string]any{"ScalableTargets": list})
	}
	return false, nil
}

func (f *fakeAWS) otherCall(op string, m map[string]any, out any) error {
	if done, err := f.listCall(op, m, out); done {
		return err
	}
	str := func(k string) string { return text(m, k) }
	switch op {
	case "DeleteEndpointConfig":
		delete(f.configs, str("EndpointConfigName"))
	case "DeleteModel":
		delete(f.models, str("ModelName"))
	case "PutMetricAlarm":
		f.alarms[str("AlarmName")] = true
		f.tag(str("AlarmName"), m)
	case "DeleteAlarms":
		for _, n := range m["AlarmNames"].([]any) {
			delete(f.alarms, n.(string))
		}
	case "RegisterScalableTarget":
		f.scaled[str("ResourceId")] = int(m["MaxCapacity"].(float64))
	case "DeregisterScalableTarget":
		delete(f.scaled, str("ResourceId"))
	case "AddTags", "PutScalingPolicy":
	default:
		return fmt.Errorf("the fake has no %s", op)
	}
	return nil
}

// settle finishes the endpoint's pending change; rollback ends an update on the old config.
func (f *fakeAWS) settle(name string, rollback bool) {
	e := f.endpoints[name]
	if !rollback {
		e.config = e.pending
	}
	e.status, e.pending = "InService", ""
}

type fakeRecipes struct {
	live   mr.Live
	body   string
	models map[int]mr.Model
}

func (r *fakeRecipes) GetLive(context.Context, string) (mr.Live, error) { return r.live, nil }
func (r *fakeRecipes) GetVersion(context.Context, string, int) (mr.Version, error) {
	return mr.Version{Body: r.body}, nil
}
func (r *fakeRecipes) GetModel(_ context.Context, _ string, n int) (mr.Model, error) {
	m, ok := r.models[n]
	if !ok {
		return m, mr.ErrNotFound
	}
	return m, nil
}

type memState struct{ recs map[string]Record }

func (m *memState) Get(_ context.Context, id string) (Record, error) { return m.recs[id], nil }
func (m *memState) Put(_ context.Context, r Record) error            { m.recs[r.RecipeID] = r; return nil }
func (m *memState) LiveRecipes(context.Context) ([]string, error)    { return []string{"rev"}, nil }
func (m *memState) OwnerUnit(context.Context, string) (string, error) {
	return "u_team", nil
}

type memGate struct {
	reserved map[string]float64
	settled  map[string]float64
	refuse   bool
	n        int
}

func (g *memGate) Reserve(_ context.Context, unit, _ string, usd float64, minutes int, _ string) (string, error) {
	if g.refuse {
		return "", &Refused{Message: "the stage compute budget has 0.10 USD left"}
	}
	if unit != "u_team" || minutes <= 0 {
		return "", fmt.Errorf("bad reservation %s %d", unit, minutes)
	}
	g.n++
	id := fmt.Sprintf("res-%d", g.n)
	g.reserved[id] = usd
	return id, nil
}

func (g *memGate) Settle(_ context.Context, id string, usd float64, _, _ string) error {
	g.settled[id] = usd
	return nil
}

type quotas int

func (q quotas) EndpointQuota(context.Context, string) (int, error) { return int(q), nil }

const reactiveBody = `{"schema":1,"recipeId":"rev","title":"t","family":"reviews","table":"reviews","purpose":"classify",
"unit":{"kind":"customer","key":["customer_id"]},"blocks":{"score":{"source":"default","version":1,"settings":{"serving":"online"}}}}`

type rig struct {
	aws     *fakeAWS
	recipes *fakeRecipes
	state   *memState
	gate    *memGate
	s       *Syncer
	now     time.Time
}

func network(v int) mr.Model {
	return mr.Model{Version: v, Made: mr.Made{Backend: mr.BackendSageMaker, Learner: mr.LearnerFinetune, JobArn: "arn:job/ceap-dev-r-ft"}}
}

func newRig(quota int) *rig {
	g := &rig{aws: newFake(), state: &memState{recs: map[string]Record{}}, gate: &memGate{reserved: map[string]float64{}, settled: map[string]float64{}},
		now: time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)}
	g.recipes = &fakeRecipes{body: reactiveBody, live: mr.Live{RecipeVersion: 1, Champion: mr.ModelRef{Version: 1}},
		models: map[int]mr.Model{1: network(1), 2: network(2), 3: {Version: 3, Made: mr.Made{Backend: mr.BackendSageMaker, Learner: mr.LearnerXGBoost}}}}
	g.s = &Syncer{SM: g.aws, Scaling: g.aws, Alarms: g.aws, Recipes: g.recipes, State: g.state, Gate: g.gate, Quotas: quotas(quota), Stage: "dev", Objects: servedObjects(), Bucket: "bkt",
		Image: "img@sha256:x", Network: Network{Subnets: []string{"s1"}, Groups: []string{"g1"}}, Now: func() time.Time { return g.now }}
	return g
}

func (g *rig) sync(t *testing.T) Report {
	t.Helper()
	rep, err := g.s.Sync(context.Background(), "rev")
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestAMoveCreatesTheEndpointThenAnUpdateFollowsItBlueGreen(t *testing.T) {
	g := newRig(30)
	if rep := g.sync(t); rep.Action != ActionCreated || rep.Endpoint != "ceap-dev-rev" {
		t.Fatalf("%+v", rep)
	}
	if len(g.gate.reserved) != 1 || g.gate.reserved["res-1"] <= 0 {
		t.Fatalf("the endpoint's hours must be reserved before it starts: %v", g.gate.reserved)
	}
	if rep := g.sync(t); rep.Action != ActionWaiting {
		t.Fatalf("while creating: %+v", rep)
	}
	g.aws.settle("ceap-dev-rev", false)
	if rep := g.sync(t); rep.Action != ActionServing || !strings.Contains(rep.Words, "serves model version 1") {
		t.Fatalf("%+v", rep)
	}
	if g.aws.scaled["endpoint/ceap-dev-rev/variant/v1"] != MaxInstances {
		t.Fatalf("autoscaling runs 1 to 4 when the quota allows: %v", g.aws.scaled)
	}
	g.checkBlueGreenUpdate(t)
}

func (g *rig) checkBlueGreenUpdate(t *testing.T) {
	t.Helper()
	g.recipes.live.Champion = mr.ModelRef{Version: 2}
	rep := g.sync(t)
	if rep.Action != ActionUpdating || !strings.Contains(rep.Words, "blue/green") {
		t.Fatalf("%+v", rep)
	}
	upd := g.aws.updates[0]["DeploymentConfig"].(map[string]any)
	alarms := upd["AutoRollbackConfiguration"].(map[string]any)["Alarms"].([]any)
	if upd["BlueGreenUpdatePolicy"] == nil || len(alarms) != 3 || !g.aws.alarms[AlarmName("ceap-dev-rev", 2, "errors")] {
		t.Fatalf("the update is blue/green and rolled back by the three alarms of version 2: %v %v", upd, g.aws.alarms)
	}
	if _, ok := g.aws.scaled["endpoint/ceap-dev-rev/variant/v1"]; ok {
		t.Fatal("autoscaling must be taken off before the update")
	}
	g.aws.settle("ceap-dev-rev", false)
	if rep := g.sync(t); rep.Action != ActionServing || g.state.recs["rev"].Serving != 2 {
		t.Fatalf("%+v %+v", rep, g.state.recs["rev"])
	}
	for name := range g.aws.alarms {
		if versionOf(name) != 2 {
			t.Fatalf("the old version's alarm %s was not deleted", name)
		}
	}
	for name := range g.aws.configs {
		if versionOf(name) != 2 {
			t.Fatalf("the old version's config %s was not deleted", name)
		}
	}
}

func TestAnUpdateThatRolledBackIsSaidAndWaitsBeforeTheNextTry(t *testing.T) {
	g := newRig(30)
	g.sync(t)
	g.aws.settle("ceap-dev-rev", false)
	g.sync(t)
	g.recipes.live.Champion = mr.ModelRef{Version: 2}
	g.sync(t)
	g.aws.settle("ceap-dev-rev", true)
	rep := g.sync(t)
	if rep.Action != ActionRolled || !strings.Contains(rep.Words, "still serves model version 1") || !strings.Contains(rep.Words, "update to version 2 rolled back") {
		t.Fatalf("%+v", rep)
	}
	if rep := g.sync(t); rep.Action != ActionWaiting || len(g.aws.updates) != 1 {
		t.Fatalf("a rolled-back version waits: %+v, %d updates", rep, len(g.aws.updates))
	}
	g.now = g.now.Add(RetryAfterRollbackMinutes*time.Minute + time.Minute)
	if rep := g.sync(t); rep.Action != ActionUpdating || len(g.aws.updates) != 2 {
		t.Fatalf("after the wait it tries again: %+v", rep)
	}
}

func TestWithNoQuotaForACopyTheUpdateIsRolling(t *testing.T) {
	g := newRig(1)
	g.sync(t)
	g.aws.settle("ceap-dev-rev", false)
	g.sync(t)
	g.recipes.live.Champion = mr.ModelRef{Version: 2}
	if rep := g.sync(t); !strings.Contains(rep.Words, "rolling") || g.aws.updates[0]["DeploymentConfig"].(map[string]any)["RollingUpdatePolicy"] == nil {
		t.Fatalf("%+v", rep)
	}
}

func TestARetireDeletesTheEndpointAndSettlesItsHours(t *testing.T) {
	g := newRig(30)
	g.sync(t)
	g.aws.settle("ceap-dev-rev", false)
	g.sync(t)
	g.now = g.now.Add(2 * time.Hour)
	g.recipes.live.Champion = mr.ModelRef{}
	rep := g.sync(t)
	if rep.Action != ActionDeleted || g.aws.endpoints["ceap-dev-rev"] != nil {
		t.Fatalf("%+v", rep)
	}
	if got := g.gate.settled["res-1"]; got <= 0 || got >= g.gate.reserved["res-1"] {
		t.Fatalf("the reservation is settled at the hours used: settled %v of %v", got, g.gate.reserved["res-1"])
	}
	if len(g.aws.configs) != 0 || len(g.aws.models) != 0 || len(g.aws.alarms) != 0 || len(g.aws.scaled) != 0 {
		t.Fatalf("the retire's own sync must leave nothing: %v %v %v %v", g.aws.configs, g.aws.models, g.aws.alarms, g.aws.scaled)
	}
	if !strings.Contains(rep.Words, "and its configs, models and alarms") {
		t.Fatalf("words %q", rep.Words)
	}
}

func TestTheCheckFindsAndClearsWhatARetiredRecipeLeft(t *testing.T) {
	g := newRig(30)
	g.sync(t)
	g.aws.settle("ceap-dev-rev", false)
	g.sync(t)
	delete(g.aws.endpoints, "ceap-dev-rev")
	g.state.recs = map[string]Record{}
	g.recipes.live.Champion = mr.ModelRef{}
	g.aws.configs["other-team-config"] = "v1"
	for _, odd := range []string{"ceap-dev-rev-v1-chk2aa", "ceap-dev-rev-by-hand"} {
		g.aws.configs[odd], g.aws.models[odd], g.aws.tags[odd] = "v1", true, "rev"
	}
	g.aws.alarms["ceap-dev-rev-old-alarm"], g.aws.tags["ceap-dev-rev-old-alarm"] = true, "rev"
	ctx := context.Background()
	found, err := g.s.Leftovers(ctx)
	if err != nil || len(found) != 1 || len(found["rev"]) < 7 {
		t.Fatalf("leftovers %v err %v: every resource tagged with the recipe, whatever its name", found, err)
	}
	if rep := g.sync(t); rep.Action != ActionNone || len(g.aws.models) == 0 {
		t.Fatalf("a plain sync of a recipe with no record does nothing: %+v", rep)
	}
	rep, err := g.s.Clear(ctx, "rev", found["rev"])
	if err != nil || rep.Action != ActionCleaned {
		t.Fatalf("%+v %v", rep, err)
	}
	if len(g.aws.configs) != 1 || g.aws.configs["other-team-config"] == "" || len(g.aws.models) != 0 || len(g.aws.alarms) != 0 {
		t.Fatalf("left: %v %v %v", g.aws.configs, g.aws.models, g.aws.alarms)
	}
	n, err := g.s.SweepScaling(ctx)
	if err != nil || n != 1 || len(g.aws.scaled) != 0 {
		t.Fatalf("the gone endpoint's scaling target: removed %d err %v left %v", n, err, g.aws.scaled)
	}
	if found, _ := g.s.Leftovers(ctx); len(found) != 0 {
		t.Fatalf("still listed: %v", found)
	}
}

func TestATagThatCannotBeReadSkipsOnlyThatResource(t *testing.T) {
	g := newRig(30)
	g.aws.models["ceap-dev-a-v1-aaaaaa"], g.aws.tags["ceap-dev-a-v1-aaaaaa"] = true, "a"
	g.aws.models["ceap-dev-b-v1-bbbbbb"], g.aws.tags["ceap-dev-b-v1-bbbbbb"] = true, "b"
	g.aws.failTags = "ceap-dev-a-v1-aaaaaa"
	found, err := g.s.Leftovers(context.Background())
	if err == nil || !strings.Contains(err.Error(), "ceap-dev-a-v1-aaaaaa") || len(found["b"]) != 1 || len(found["a"]) != 0 {
		t.Fatalf("found %v err %v", found, err)
	}
}

func TestATreeChampionOrABatchRecipeHasNoEndpoint(t *testing.T) {
	g := newRig(30)
	g.recipes.live.Champion = mr.ModelRef{Version: 3}
	if rep := g.sync(t); rep.Action != ActionNone || len(g.aws.endpoints) != 0 {
		t.Fatalf("%+v", rep)
	}
	g = newRig(30)
	g.recipes.body = strings.Replace(reactiveBody, `"serving":"online"`, `"serving":"batch"`, 1)
	if rep := g.sync(t); rep.Action != ActionNone || len(g.aws.endpoints) != 0 {
		t.Fatalf("%+v", rep)
	}
}

func TestABudgetRefusalStartsNoEndpoint(t *testing.T) {
	g := newRig(30)
	g.gate.refuse = true
	rep := g.sync(t)
	if rep.Action != ActionRefused || !strings.Contains(rep.Words, "0.10 USD left") || len(g.aws.endpoints) != 0 {
		t.Fatalf("%+v", rep)
	}
}

func TestADayRolloverSettlesAndReservesAgain(t *testing.T) {
	g := newRig(30)
	g.sync(t)
	g.aws.settle("ceap-dev-rev", false)
	g.sync(t)
	g.now = g.now.Add(8 * time.Hour)
	g.sync(t)
	if len(g.gate.reserved) != 2 || g.gate.settled["res-1"] <= 0 || g.state.recs["rev"].Reservation != "res-2" {
		t.Fatalf("reserved %v settled %v rec %+v", g.gate.reserved, g.gate.settled, g.state.recs["rev"])
	}
}

func TestNamesFitSageMakerAndOnlyOwnNamesAreCleaned(t *testing.T) {
	long := strings.Repeat("a", 70)
	if n := Name("dev", long); len(n) > maxName {
		t.Fatalf("%s is %d characters", n, len(n))
	}
	e := Name("dev", "rev")
	c := VersionName(e, 12, "x")
	if !Owns(e, c) || versionOf(c) != 12 || Owns(e, VersionName(Name("dev", "rev-v2"), 3, "x")) {
		t.Fatalf("ownership of %s", c)
	}
	long = Name("dev", strings.Repeat("b", 56))
	if c := VersionName(long, 7, "x"); len(c) > maxName || !Owns(long, c) {
		t.Fatalf("%s (%d)", c, len(c))
	}
}

// servedObjects already holds every serving copy, so a deploy in these tests never unpacks an archive.
func servedObjects() *servedAll { return &servedAll{memObjects: newObjects()} }

type servedAll struct{ *memObjects }

func (servedAll) HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	return &s3.HeadObjectOutput{}, nil
}

func TestAFailedListStopsNoOtherPartOfAClear(t *testing.T) {
	g := newRig(30)
	for _, n := range []string{"ceap-dev-gone-v1-aaaaaa", "ceap-dev-gone-by-hand"} {
		g.aws.configs[n], g.aws.models[n], g.aws.tags[n] = "v1", true, "gone"
	}
	g.aws.alarms["ceap-dev-gone-v1-errors"], g.aws.tags["ceap-dev-gone-v1-errors"] = true, "gone"
	tagged := []Tagged{{KindConfig, "ceap-dev-gone-v1-aaaaaa"}, {KindConfig, "ceap-dev-gone-by-hand"}, {KindModel, "ceap-dev-gone-by-hand"}}
	g.recipes.live.Champion = mr.ModelRef{}
	g.aws.failOp = "ListModels"
	_, err := g.s.Clear(context.Background(), "gone", tagged)
	if err == nil || !strings.Contains(err.Error(), "ListModels") {
		t.Fatalf("the failed list must be returned, got %v", err)
	}
	if len(g.aws.configs) != 0 || len(g.aws.alarms) != 0 || g.aws.models["ceap-dev-gone-by-hand"] {
		t.Fatalf("every other part of the clear must still run, the endpoint's own alarm too: configs %v alarms %v models %v",
			g.aws.configs, g.aws.alarms, g.aws.models)
	}
	g.aws.failOp = "DeleteEndpointConfig"
	g.aws.configs["ceap-dev-gone-by-hand-2"], g.aws.alarms["ceap-dev-gone-odd-alarm"] = "v2", true
	g.aws.models["ceap-dev-gone-odd-model"] = true
	_, err = g.s.Clear(context.Background(), "gone", []Tagged{{KindConfig, "ceap-dev-gone-by-hand-2"}, {KindModel, "ceap-dev-gone-odd-model"},
		{KindAlarm, "ceap-dev-gone-odd-alarm"}})
	if err == nil || len(g.aws.alarms) != 0 || g.aws.models["ceap-dev-gone-odd-model"] {
		t.Fatalf("a failed config delete must not keep the tagged model or alarm: err %v models %v alarms %v", err, g.aws.models, g.aws.alarms)
	}
}

// goneRig is a recipe with no live model and no endpoint that left its own configs and models of versions 1 and 2.
func goneRig() *rig {
	g := newRig(30)
	g.recipes.live.Champion = mr.ModelRef{}
	for _, n := range []string{"ceap-dev-rev-v1-aaaaaa", "ceap-dev-rev-v2-bbbbbb"} {
		g.aws.configs[n], g.aws.models[n] = "v1", true
	}
	return g
}

func TestAFailedConfigListStillCleansTheModels(t *testing.T) {
	g := goneRig()
	g.aws.failOp = "ListEndpointConfigs"
	_, err := g.s.Clear(context.Background(), "rev", nil)
	if err == nil || !strings.Contains(err.Error(), "ListEndpointConfigs") {
		t.Fatalf("the failed config list must be returned, got %v", err)
	}
	if len(g.aws.models) != 0 {
		t.Fatalf("the models must still go: %v", g.aws.models)
	}
}

func TestASyncOfAGoneRecipeReturnsItsCleanError(t *testing.T) {
	g := goneRig()
	g.state.recs["rev"] = Record{RecipeID: "rev", State: ActionDeleted}
	g.aws.failOp = "ListModels"
	_, err := g.s.Sync(context.Background(), "rev")
	if err == nil || !strings.Contains(err.Error(), "ListModels") {
		t.Fatalf("a plain sync must return the clean's error, got %v", err)
	}
	if len(g.aws.configs) != 0 {
		t.Fatalf("the configs must still go: %v", g.aws.configs)
	}
}

func TestOneFailedDeleteStopsNoOtherDeleteOfItsKind(t *testing.T) {
	g := goneRig()
	g.aws.failName = "ceap-dev-rev-v1-aaaaaa"
	_, err := g.s.Clear(context.Background(), "rev", nil)
	if err == nil || !strings.Contains(err.Error(), "ceap-dev-rev-v1-aaaaaa") {
		t.Fatalf("the failed delete must be returned, got %v", err)
	}
	if g.aws.models["ceap-dev-rev-v2-bbbbbb"] || g.aws.configs["ceap-dev-rev-v2-bbbbbb"] != "" {
		t.Fatalf("the other config and model must still go: configs %v models %v", g.aws.configs, g.aws.models)
	}
}
