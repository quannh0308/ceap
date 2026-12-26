package endpoints

import (
	"context"
	"fmt"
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
	nth   int                 // 0 fails every call of it; N fails only its Nth call in the clear
	left  map[string][]string // what must still be there, by kind; a kind not named must be empty; nil keeps all
	inErr []string            // what the returned error must carry, beyond each injected error
}

func (r clearRow) name() string {
	if r.nth == 0 {
		return r.call
	}
	return fmt.Sprintf("%s#%d", r.call, r.nth)
}

// clearRows names every AWS call a clear makes and what failing it alone must leave.
func clearRows() []clearRow {
	configs := sortedOf(append(slices.Clone(ownConfigs), tagConfig))
	models := sortedOf(append(slices.Clone(ownModels), tagModel))
	own := map[string][]string{KindConfig: ownConfigs, KindModel: ownModels, KindAlarm: {ownAlarm}}
	return []clearRow{
		{"DescribeEndpoint", 0, nil, []string{"DescribeEndpoint"}},
		// the second DescribeEndpoint is clean's: without it clean deletes nothing, and the tagged deletes still run
		{"DescribeEndpoint", 2, own, []string{"DescribeEndpoint"}},
		{"ListEndpointConfigs", 0, map[string][]string{KindConfig: ownConfigs}, []string{"ListEndpointConfigs"}},
		{"DeleteEndpointConfig", 0, map[string][]string{KindConfig: configs}, append([]string{"DeleteEndpointConfig"}, configs...)},
		{"ListModels", 0, map[string][]string{KindModel: ownModels}, []string{"ListModels"}},
		{"DeleteModel", 0, map[string][]string{KindModel: models}, append([]string{"DeleteModel"}, models...)},
		{"DescribeAlarms", 0, map[string][]string{KindAlarm: {ownAlarm}}, []string{"DescribeAlarms"}},
		{"DeleteAlarms", 0, map[string][]string{KindAlarm: sortedOf([]string{ownAlarm, tagAlarm})}, []string{"DeleteAlarms", ownAlarm, tagAlarm}},
	}
}

// TestEveryCallOfAClearFailsAlone fails each AWS call a clear makes, alone. Every other part must still run, and the
// returned error must carry the failed call's error, with every name that call was about. Only the first
// DescribeEndpoint stops the clear: its answer says whether the endpoint exists, so without it nothing is safe to
// delete.
func TestEveryCallOfAClearFailsAlone(t *testing.T) {
	rows := clearRows()
	g := leftRig()
	if _, err := g.s.Clear(context.Background(), "gone", leftTagged); err != nil {
		t.Fatal(err)
	}
	for kind, names := range leftNow(g) {
		if len(names) != 0 {
			t.Fatalf("with no failure the clear leaves no %s: %v", kind, names)
		}
	}
	checkCallsNamed(t, rows, g.aws.calls, true)
	for _, r := range rows {
		t.Run(r.name(), func(t *testing.T) { checkClearFailure(t, rows, r) })
	}
}

// TestEveryPairOfCallsOfAClearFailsTogether fails each pair of the table's rows at once, so a part that keeps only its
// first error, or stops at the first failed kind, is caught. A new row adds its pairs.
func TestEveryPairOfCallsOfAClearFailsTogether(t *testing.T) {
	rows := clearRows()
	for i := range rows {
		for j := i + 1; j < len(rows); j++ {
			a, b := rows[i], rows[j]
			t.Run(a.name()+"+"+b.name(), func(t *testing.T) { checkClearFailure(t, rows, a, b) })
		}
	}
}

// checkCallsNamed fails on a call no row names; with all, every row's call must also have been made.
func checkCallsNamed(t *testing.T, rows []clearRow, calls []string, all bool) {
	t.Helper()
	named, made := map[string]bool{}, map[string]bool{}
	for _, r := range rows {
		named[r.call] = true
	}
	for _, call := range calls {
		if !named[call] {
			t.Fatalf("the clear makes a %s call no row of this table fails; add one", call)
		}
		made[call] = true
	}
	if all && len(made) != len(named) {
		t.Fatalf("rows name calls the clear no longer makes: made %v, rows %v", slices.Sorted(maps.Keys(made)), slices.Sorted(maps.Keys(named)))
	}
}

// checkClearFailure fails the rows' calls together. What is left is what each row leaves, together, or everything
// when one row stops the clear. The error must carry every error the fake injected, and, for one row alone, that
// row's words. Every call made, on this failing run too, must be one the table names.
func checkClearFailure(t *testing.T, rows []clearRow, fail ...clearRow) {
	t.Helper()
	g := leftRig()
	want, stops := failRows(g, fail)
	_, err := g.s.Clear(context.Background(), "gone", leftTagged)
	checkCallsNamed(t, rows, g.aws.calls, false)
	if err == nil {
		t.Fatal("the failed calls' errors must be returned")
	}
	carry := slices.Clone(g.aws.injected)
	if len(fail) == 1 && !stops {
		carry = append(carry, fail[0].inErr...)
	}
	for _, s := range carry {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("the error must carry %q: %v", s, err)
		}
	}
	for kind, got := range leftNow(g) {
		if len(got) != len(want[kind]) || (len(got) > 0 && !slices.Equal(got, want[kind])) {
			t.Fatalf("%s left: got %v, want %v (every part the failed calls do not touch must still run)", kind, got, want[kind])
		}
	}
}

// failRows sets the fake to fail the rows' calls and says what must be left: every row's left together, or
// everything when one row stops the clear.
func failRows(g *rig, fail []clearRow) (want map[string][]string, stops bool) {
	before := leftNow(g)
	g.aws.fail = map[string]int{}
	want = map[string][]string{}
	for _, r := range fail {
		if n, ok := g.aws.fail[r.call]; !ok || r.nth == 0 || n != 0 {
			g.aws.fail[r.call] = r.nth
		}
		stops = stops || r.left == nil
		for kind, names := range r.left {
			want[kind] = slices.Compact(sortedOf(append(want[kind], names...)))
		}
	}
	if stops {
		return before, true
	}
	return want, false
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
