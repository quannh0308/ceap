package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"math"
	"os"
	"slices"
	"strconv"
	"sync"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	// appGlueMinutes and appGlueUSD are what the gate reserves for one block app run: two G.1X workers for ten
	// minutes at 0.44 USD a DPU-hour, start-up included.
	appGlueMinutes = 10
	appGlueUSD     = 0.15
	appFloorSecs   = 60
	maxMessage     = 300
	appRule        = "app"
)

// ownBlocks run CEAP's code whatever a recipe or an app says: Swap refuses them by name before it looks up an app.
var ownBlocks = []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm}

// armColumns are columns a select app may not write: it never chooses who is held out.
var armColumns = []string{"arm", "holdout", "control", "held"}

// appState holds the recipe store the app blocks read the live version and past runs from; tests set it.
type appState struct {
	store *mr.Store
	once  sync.Once
	err   error
}

var apps = &appState{}

func (a *appState) ready(ctx context.Context) error {
	a.once.Do(func() {
		if a.store != nil {
			return
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			a.err = err
			return
		}
		a.store = mr.NewStore(dynamodb.NewFromConfig(cfg), s3.NewFromConfig(cfg), os.Getenv("CEAP_TABLE_NAME"), os.Getenv("CEAP_ARTIFACTS_BUCKET"))
		a.store.PostMoveHooks = append(a.store.PostMoveHooks, mr.SyncAfterMove(lambda.NewFromConfig(cfg), os.Getenv("CEAP_REGISTRY_SYNC_FUNCTION")),
			mr.EndpointsAfterMove(lambda.NewFromConfig(cfg), os.Getenv("CEAP_ENDPOINTS_FUNCTION")))
	})
	return transient(a.err)
}

// swapBlock gives the handler of a block an app fills: a code select or send block, or the trial of an experiment
// whose proposal swaps in a code select. Every other block keeps its own handler.
func swapBlock(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if slices.Contains(ownBlocks, in.Block) || slices.Contains(runner.Protected, in.Block) {
		return runner.Handler{}, false, permanent("the %s block runs CEAP's own code only; no app can fill it", in.Block)
	}
	if err := ensureReady(ctx); err != nil {
		return runner.Handler{}, false, err
	}
	if in.Block == mr.BlockTrial {
		return holdoutHandler(ctx, in)
	}
	if in.Version.Source != mr.SourceCode {
		return runner.Handler{}, false, nil
	}
	switch in.Block {
	case mr.BlockSelect:
		return selectAppHandler(ctx, in)
	case mr.BlockSend:
		return sendAppHandler(ctx, in)
	case mr.BlockScore:
		return scoreAppHandler(ctx, in)
	case mr.BlockFeatures:
		return featuresAppHandler(ctx, in)
	}
	return runner.Handler{}, false, permanent("the %s block takes no code app", in.Block)
}

func appInKey(runID, block string) string { return fmt.Sprintf("block-in/%s/%s/in.json", runID, block) }
func appOutKey(runID, block string) string {
	return fmt.Sprintf("block-out/%s/%s/out.json", runID, block)
}

// appCopy is the input copy of one app run: the rows its block reads, with every unit key hashed.
type appCopy struct {
	RecipeID string           `json:"recipeId"`
	Purpose  string           `json:"purpose"`
	Settings json.RawMessage  `json:"settings,omitempty"`
	Units    []map[string]any `json:"units"`
}

// appKeys map each hashed key of a copy back to its unit key; they stay under executions/, which the app cannot read.
type appKeys struct {
	Keys map[string]string `json:"keys"`
}

type appOut struct {
	Rows    []map[string]any `json:"rows"`
	Report  map[string]any   `json:"report"`
	Error   string           `json:"error"`
	Seconds float64          `json:"seconds"`
}

// readBundle is the stored record of the bundle a block version pins, refused when it was uploaded to another family
// or does not fill the block for the recipe's purpose.
func readBundle(ctx context.Context, r mr.Recipe, block string, ref *mr.AppRef) (app.BlockBundle, app.BlockApp, error) {
	if ref == nil {
		return app.BlockBundle{}, app.BlockApp{}, permanent("the code %s block names no app", block)
	}
	b, err := app.ReadBundleRecord(ctx, lakeObject, ref.App, ref.SHA256, r.Family)
	if err != nil {
		return b, app.BlockApp{}, permanent("%v", err)
	}
	if b.Family != r.Family || b.SHA256 != ref.SHA256 {
		return b, app.BlockApp{}, permanent("the bundle %s was uploaded to %s, not to %s", ref.App, b.Family, r.Family)
	}
	ba, ok := b.FindBlock(block, r.Purpose)
	if !ok {
		return b, ba, permanent("the app %s does not fill the %s block for a %s recipe", ref.App, block, r.Purpose)
	}
	return b, ba, nil
}

// lakeObject reads one object of the artifacts bucket through the lake, for the bundle records.
func lakeObject(ctx context.Context, key string) ([]byte, error) {
	var raw json.RawMessage
	err := world.Lake.GetJSON(ctx, key, &raw)
	return raw, err
}

func hashKey(salt []byte, key string) string {
	sum := sha256.Sum256(append(slices.Clone(salt), key...))
	return hex.EncodeToString(sum[:12])
}

// unitRow is what an app sees of a unit: its hashed key and the numbers CEAP scored, never its arm or send state; a
// person unit carries no place or time fields.
func unitRow(u *Unit, hashed string, person bool) map[string]any {
	row := map[string]any{"unitKey": hashed, "score": u.Score, "rows": u.Rows}
	if len(u.Values) > 0 {
		row["values"] = u.Values
	}
	if u.Segment != "" {
		row["segment"] = u.Segment
	}
	if u.Features != nil {
		row["features"] = u.Features
	}
	if person {
		return row
	}
	for k, v := range map[string]any{"zone": u.Zone, "day": u.Day, "at": u.At, "band": u.Band} {
		if v != "" {
			row[k] = v
		}
	}
	row["hour"], row["peak"], row["low"], row["high"] = u.Hour, u.Peak, u.Low, u.High
	return row
}

// writeCopy writes an app's input copy and its key map, once per run of the block: a copy is not written again
// after the app wrote its output.
func writeCopy(ctx context.Context, in *runner.BlockInput, units []Unit, settings json.RawMessage) error {
	var done appOut
	if world.Lake.GetJSON(ctx, appOutKey(in.Flow.RunID, in.Block), &done) == nil {
		return nil
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	person := in.Recipe.IsPersonUnit() || in.Recipe.Unit.Kind == mr.UnitOrder
	cp := appCopy{RecipeID: in.Flow.RecipeID, Purpose: in.Recipe.Purpose, Settings: settings, Units: make([]map[string]any, 0, len(units))}
	keys := appKeys{Keys: map[string]string{}}
	for j := range units {
		h := hashKey(salt, units[j].Key)
		keys.Keys[h] = units[j].Key
		cp.Units = append(cp.Units, unitRow(&units[j], h, person))
	}
	if err := world.Lake.PutJSON(ctx, snapshotKey(in.Flow.RunID, in.Block, "appkeys"), keys); err != nil {
		return err
	}
	return world.Lake.PutJSON(ctx, appInKey(in.Flow.RunID, in.Block), cp)
}

// appSeconds is the app's estimate from its cost rate on two workers, with a floor; the loader stops it at twice that.
func appSeconds(rows int, perWorkerSecond int64) int {
	if perWorkerSecond <= 0 {
		perWorkerSecond = 1
	}
	return appFloorSecs + int(math.Ceil(float64(rows)/float64(2*perWorkerSecond)))
}

func appGlue(in *runner.BlockInput, b app.BlockBundle, ba app.BlockApp, rows int, collect func(context.Context, *runner.BlockInput) (runner.Output, error)) runner.Handler {
	if ba.Runtime == app.RuntimeSageMakerEndpoint {
		return endpointHandler(in, b, ba, collect)
	}
	return runner.Handler{Kind: runner.KindGlue, Job: fmt.Sprintf("ceap-%s-block-app", os.Getenv("CEAP_STAGE")), USD: appGlueUSD, Minutes: appGlueMinutes,
		Args: map[string]string{"--app": b.App, "--sha256": b.SHA256, "--entry": ba.Entry, "--in_key": appInKey(in.Flow.RunID, in.Block),
			"--out_key": appOutKey(in.Flow.RunID, in.Block), "--seconds": strconv.Itoa(2 * appSeconds(rows, ba.Cost.RowsPerWorkerSecond))},
		Collect: collect}
}

// readAppOut is what the app wrote, with its key map; an app that failed or ran out of time fails its block.
func readAppOut(ctx context.Context, in *runner.BlockInput, appID string) (appOut, appKeys, error) {
	var out appOut
	var keys appKeys
	if err := world.Lake.GetJSON(ctx, appOutKey(in.Flow.RunID, in.Block), &out); err != nil {
		return out, keys, permanent("the app %s wrote no output: %v", appID, err)
	}
	if out.Error != "" {
		return out, keys, permanent("the app %s failed: %s", appID, out.Error)
	}
	err := world.Lake.GetJSON(ctx, snapshotKey(in.Flow.RunID, in.Block, "appkeys"), &keys)
	return out, keys, err
}

// selectPick is one row of a select app's output after its check.
type selectPick struct {
	key    string
	rank   float64
	ranked bool
}

// checkSelectRow checks one output row: its unit key, no arm column, a whole-number rank and a reason in words; it
// counts the columns it drops.
func checkSelectRow(i int, row map[string]any, known map[string]string) (p selectPick, dropped int, err error) {
	key, ok := row["unitKey"].(string)
	if !ok || key == "" {
		return p, 0, permanent("row %d has no unitKey text", i+1)
	}
	if _, ok := known[key]; !ok {
		return p, 0, permanent("row %d names a unit that is not in the input", i+1)
	}
	p = selectPick{key: key, rank: float64(i + 1)}
	for col, v := range row {
		switch {
		case col == "unitKey":
		case slices.Contains(armColumns, col):
			return p, 0, permanent("a select app's output has no %s column; CEAP's arm step chooses who is held out", col)
		case col == "rank":
			r, ok := v.(float64)
			if !ok || r != math.Trunc(r) {
				return p, 0, permanent("row %d: rank must be a whole number", i+1)
			}
			p.rank, p.ranked = r, true
		case col == "reason":
			if _, ok := v.(string); !ok {
				return p, 0, permanent("row %d: reason must be words", i+1)
			}
		default:
			dropped++
		}
	}
	return p, dropped, nil
}

// CheckSelectRows is the select contract check: one row per picked unit, each a unit of the input, with an optional
// whole-number rank and a reason in words; extra columns are dropped and an arm column fails the check.
func CheckSelectRows(rows []map[string]any, known map[string]string) (picked []string, dropped int, err error) {
	if rows == nil {
		return nil, 0, permanent("the app returned no list of rows")
	}
	if len(rows) > mr.MaxSelectN {
		return nil, 0, permanent("the app picked %d units; a select picks at most %d", len(rows), mr.MaxSelectN)
	}
	picks := make([]selectPick, 0, len(rows))
	seen := map[string]bool{}
	ranked := false
	for i, row := range rows {
		p, extra, err := checkSelectRow(i, row, known)
		if err != nil {
			return nil, 0, err
		}
		if seen[p.key] {
			return nil, 0, permanent("row %d picks a unit twice", i+1)
		}
		seen[p.key], dropped, ranked = true, dropped+extra, ranked || p.ranked
		picks = append(picks, p)
	}
	if ranked {
		slices.SortStableFunc(picks, func(a, b selectPick) int { return cmp.Compare(a.rank, b.rank) })
	}
	for _, p := range picks {
		picked = append(picked, known[p.key])
	}
	return picked, dropped, nil
}

// selectInput are the units a select reads: the filter's kept units, only in treated zones for a zone-hour recipe,
// so an app never sees a held zone.
func selectInput(ctx context.Context, in *runner.BlockInput) (units []Unit, dropped []string, err error) {
	data, err := mainData(in)
	if err != nil {
		return nil, nil, err
	}
	if units, err = readUnits(ctx, data, "kept"); err != nil {
		return nil, nil, err
	}
	held, dropped, err := zoneHeld(ctx, in, data, units)
	if err != nil {
		return nil, nil, err
	}
	return inTreatedZones(units, held), dropped, nil
}

func selectAppHandler(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockSelect, in.Version.App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	units, _, err := selectInput(ctx, in)
	if err != nil {
		return runner.Handler{}, false, err
	}
	if err := writeCopy(ctx, in, units, in.Version.Settings); err != nil {
		return runner.Handler{}, false, err
	}
	return appGlue(in, b, ba, len(units), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		return collectSelect(ctx, in, b)
	}), true, nil
}

// appPicks are the units an app picked, in its order, after the contract check.
func appPicks(ctx context.Context, in *runner.BlockInput, units []Unit, b app.BlockBundle) ([]Unit, map[string]any, error) {
	out, keys, err := readAppOut(ctx, in, b.App)
	if err != nil {
		return nil, nil, err
	}
	picked, extra, err := CheckSelectRows(out.Rows, keys.Keys)
	if err != nil {
		return nil, nil, err
	}
	byKey := map[string]Unit{}
	for j := range units {
		byKey[units[j].Key] = units[j]
	}
	var list []Unit
	for _, k := range picked {
		u, ok := byKey[k]
		if !ok {
			return nil, nil, permanent("the app picked a unit that left the input")
		}
		list = append(list, u)
	}
	about := map[string]any{"app": b.App, "sha256": b.SHA256, "droppedColumns": extra, "seconds": out.Seconds, "report": orMap(out.Report),
		"note": "What the app says about itself is shown and never used."}
	return list, about, nil
}

func orMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func collectSelect(ctx context.Context, in *runner.BlockInput, b app.BlockBundle) (runner.Output, error) {
	units, dropped, err := selectInput(ctx, in)
	if err != nil {
		return runner.Output{}, err
	}
	picked, about, err := appPicks(ctx, in, units, b)
	if err != nil {
		return runner.Output{}, err
	}
	for i := range picked {
		picked[i].Rank, picked[i].Reason = i+1, pickReason(in.Recipe, picked[i])
	}
	key, err := writeUnits(ctx, in, "picked", picked)
	if err != nil {
		return runner.Output{}, err
	}
	out := map[string]any{"picked": tableRef(lakeTable(in.Recipe.Family, "picked", in.Recipe.RecipeID), key), "pickedCount": len(picked),
		"rule": appRule + " " + b.App, "droppedPairs": orEmpty(dropped), "app": about}
	words := fmt.Sprintf("The app %s picked %d of %d units; CEAP checked its output against the select contract.", b.App, len(picked), len(units))
	return runner.Output{Data: out, Counts: runner.Counts{In: int64(len(units)), Out: int64(len(picked))}, Sentence: words, CostUSD: appGlueUSD}, nil
}
