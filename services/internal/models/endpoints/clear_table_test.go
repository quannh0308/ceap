package endpoints

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// A gone recipe's leftovers: configs, models and an alarm the endpoint's own names own, and one of each kind found
// only by its tag.
var (
	ownConfigs = []string{"ceap-dev-gone-v1-aaaaaa", "ceap-dev-gone-v2-bbbbbb"}
	ownModels  = []string{"ceap-dev-gone-v1-cccccc", "ceap-dev-gone-v2-dddddd"}
	ownAlarm   = "ceap-dev-gone-v1-errors"
	tagConfig  = "ceap-dev-gone-by-hand-c"
	tagModel   = "ceap-dev-gone-by-hand-m"
	tagAlarm   = "ceap-dev-gone-odd-alarm"
)

func leftRig() *rig {
	g := newRig(30)
	g.recipes.live.Champion = mr.ModelRef{}
	for i := range ownConfigs {
		g.aws.configs[ownConfigs[i]], g.aws.models[ownModels[i]] = "v1", true
	}
	g.aws.configs[tagConfig], g.aws.models[tagModel] = "v1", true
	g.aws.alarms[ownAlarm], g.aws.alarms[tagAlarm] = true, true
	return g
}

var leftTagged = []Tagged{{KindConfig, tagConfig}, {KindModel, tagModel}, {KindAlarm, tagAlarm}}

// leftNow is what is still there, by kind.
func leftNow(g *rig) map[string][]string {
	return map[string][]string{
		KindConfig: slices.Sorted(maps.Keys(g.aws.configs)),
		KindModel:  slices.Sorted(maps.Keys(g.aws.models)),
		KindAlarm:  slices.Sorted(maps.Keys(g.aws.alarms)),
	}
}

type clearRow struct {
	call  string
	left  map[string][]string // what must still be there, by kind; a kind not named must be empty; nil keeps all
	inErr []string            // what the returned error must carry
}

// clearRows names every AWS call a clear makes and what failing it alone must leave.
func clearRows() []clearRow {
	configs := sortedOf(append(slices.Clone(ownConfigs), tagConfig))
	models := sortedOf(append(slices.Clone(ownModels), tagModel))
	return []clearRow{
		{"DescribeEndpoint", nil, []string{"DescribeEndpoint"}},
		{"ListEndpointConfigs", map[string][]string{KindConfig: ownConfigs}, []string{"ListEndpointConfigs"}},
		{"DeleteEndpointConfig", map[string][]string{KindConfig: configs}, append([]string{"DeleteEndpointConfig"}, configs...)},
		{"ListModels", map[string][]string{KindModel: ownModels}, []string{"ListModels"}},
		{"DeleteModel", map[string][]string{KindModel: models}, append([]string{"DeleteModel"}, models...)},
		{"DescribeAlarms", map[string][]string{KindAlarm: {ownAlarm}}, []string{"DescribeAlarms"}},
		{"DeleteAlarms", map[string][]string{KindAlarm: sortedOf([]string{ownAlarm, tagAlarm})}, []string{"DeleteAlarms", ownAlarm, tagAlarm}},
	}
}

// TestEveryCallOfAClearFailsAlone fails each AWS call a clear makes, alone. Every other part must still run, and the
// returned error must carry the failed call's error, with every name that call was about. Only DescribeEndpoint stops
// the clear: its answer says which config is in use, so without it nothing is safe to delete.
func TestEveryCallOfAClearFailsAlone(t *testing.T) {
	rows := clearRows()
	checkEveryCallHasARow(t, rows)
	for _, r := range rows {
		t.Run(r.call, func(t *testing.T) { checkClearRow(t, r) })
	}
}

// checkEveryCallHasARow runs a clear with no failure: it must leave nothing, and make exactly the calls the rows name.
func checkEveryCallHasARow(t *testing.T, rows []clearRow) {
	t.Helper()
	g := leftRig()
	if _, err := g.s.Clear(context.Background(), "gone", leftTagged); err != nil {
		t.Fatal(err)
	}
	for kind, names := range leftNow(g) {
		if len(names) != 0 {
			t.Fatalf("with no failure the clear leaves no %s: %v", kind, names)
		}
	}
	named, made := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		named[r.call] = true
	}
	for _, call := range g.aws.calls {
		if !named[call] {
			t.Fatalf("the clear makes a %s call no row of this table fails; add one", call)
		}
		made[call] = true
	}
	if len(made) != len(named) {
		t.Fatalf("rows name calls the clear no longer makes: made %v, rows %v", slices.Sorted(maps.Keys(made)), slices.Sorted(maps.Keys(named)))
	}
}

func checkClearRow(t *testing.T, r clearRow) {
	t.Helper()
	g := leftRig()
	want := r.left
	if want == nil {
		want = leftNow(g)
	}
	g.aws.failOp = r.call
	_, err := g.s.Clear(context.Background(), "gone", leftTagged)
	if err == nil {
		t.Fatal("the failed call's error must be returned")
	}
	for _, s := range r.inErr {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("the error must carry %q: %v", s, err)
		}
	}
	for kind, got := range leftNow(g) {
		if len(got) != len(want[kind]) || (len(got) > 0 && !slices.Equal(got, want[kind])) {
			t.Fatalf("%s left: got %v, want %v (every part the failed call does not touch must still run)", kind, got, want[kind])
		}
	}
}

func TestTwoFailedDeletesOfOneKindAreBothReturned(t *testing.T) {
	g := leftRig()
	g.aws.failName = ownConfigs[0] + "," + tagConfig
	_, err := g.s.Clear(context.Background(), "gone", leftTagged)
	if err == nil || !strings.Contains(err.Error(), ownConfigs[0]) || !strings.Contains(err.Error(), tagConfig) {
		t.Fatalf("both failed deletes must be in the error, got %v", err)
	}
	g = leftRig()
	g.aws.failName = strings.Join(ownConfigs, ",")
	_, err = g.s.Clear(context.Background(), "gone", leftTagged)
	if err == nil || !strings.Contains(err.Error(), ownConfigs[0]) || !strings.Contains(err.Error(), ownConfigs[1]) {
		t.Fatalf("two failed deletes inside one list must both be in the error, got %v", err)
	}
	if left := leftNow(g); !slices.Equal(left[KindConfig], ownConfigs) || len(left[KindModel]) != 0 || len(left[KindAlarm]) != 0 {
		t.Fatalf("left %v", left)
	}
}

func sortedOf(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return out
}
