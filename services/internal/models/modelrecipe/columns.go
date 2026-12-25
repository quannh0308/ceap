package modelrecipe

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ColumnTypes answers a column's type from the family's profile; column "" asks whether the table is known.
type ColumnTypes func(table, column string) (typ string, ok bool)

// Column roles, set on every settings field by its `col` tag. A field that names columns says how each is read;
// "-" is a field that names no column; "rule" and "group" are columns checked by their own rule checks; "nested" is a
// struct or list of structs whose own fields carry tags. "need" on any field makes it required.
const (
	roleNone     = "-"
	roleAny      = "any"
	roleKey      = "key"
	roleTime     = "time"
	roleNumber   = "number"
	roleRule     = "rule"
	roleGroup    = "group"
	roleRuleSpec = "rulespec"
	roleNested   = "nested"
	roleNeed     = "need"
)

var (
	columnRoles = []string{roleNone, roleAny, roleKey, roleTime, roleNumber, roleRule, roleGroup, roleRuleSpec, roleNested, roleNeed}
	timeType    = regexp.MustCompile(`^(timestamp|date)`)
	numberType  = regexp.MustCompile(`^(int|bigint|smallint|tinyint|double|float|decimal|long|real)`)
)

// BlockSettings are the settings type of each block whose settings CEAP's own code reads.
var BlockSettings = map[string]any{BlockData: DataSettings{}, BlockFeatures: FeatureSettings{}, BlockTarget: TargetSettings{},
	BlockTrain: TrainSettings{}, BlockJudge: JudgeSettings{}, BlockScore: ScoreSettings{}, BlockFilter: FilterSettings{},
	BlockSelect: SelectSettings{}, BlockSend: SendSettings{}, BlockMeasure: MeasureSettings{}}

// ColumnProblems checks every setting a block reads against the family's profile, from the settings types' own `col`
// tags: each column it names is in its table and has the type its role needs (a time is a date or time, a number
// feature is a number), and each required setting is set, at any depth. A block of an app (source code) is the
// app's to read, and a table the profile does not know (a derived table) is left to the run. With no profile (types
// nil) it makes the checks that need none: required settings and number ranges.
func ColumnProblems(r Recipe, types ColumnTypes) []Problem {
	if types == nil {
		types = func(string, string) (string, bool) { return "", false }
	}
	var problems []Problem
	names := make([]string, 0, len(r.Blocks))
	for name := range r.Blocks {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		b := r.Blocks[name]
		kind, ok := BlockSettings[name]
		if !ok || b.Source == SourceCode || len(b.Settings) == 0 {
			continue
		}
		v := reflect.New(reflect.TypeOf(kind))
		if json.Unmarshal(b.Settings, v.Interface()) != nil {
			continue
		}
		table := r.Table
		if t := v.Elem().FieldByName("Table"); t.IsValid() && t.Kind() == reflect.String && t.String() != "" {
			table = t.String()
		}
		w := walker{r: r, types: types, table: table, known: tableKnown(types, table)}
		w.walk("blocks."+name+".settings", v.Elem())
		problems = append(problems, w.problems...)
	}
	return problems
}

func tableKnown(types ColumnTypes, table string) bool {
	_, ok := types(table, "")
	return ok
}

type walker struct {
	r        Recipe
	types    ColumnTypes
	table    string
	known    bool
	problems []Problem
}

func (w *walker) add(field, format string, args ...any) {
	w.problems = append(w.problems, Problem{Field: field, Reason: fmt.Sprintf(format, args...)})
}

func (w *walker) walk(path string, v reflect.Value) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		roles := strings.Split(f.Tag.Get("col"), ",")
		field := path + "." + name
		fv := v.Field(i)
		if slices.Contains(roles, roleNeed) && fv.IsZero() {
			w.add(field, "is required: name it in the settings")
			continue
		}
		w.inRange(field, f, fv)
		switch {
		case slices.Contains(roles, roleNested):
			w.nested(field, fv)
		case slices.Contains(roles, roleRuleSpec):
			w.ruleSpec(field, fv)
		default:
			for _, role := range roles {
				if role == roleAny || role == roleKey || role == roleTime || role == roleNumber {
					w.columns(field, role, columnNames(fv))
				}
			}
		}
	}
}

// inRange refuses a number setting outside the bounds its `min` and `max` tags give. A setting left out (zero) takes
// its default, so it is not checked.
func (w *walker) inRange(field string, f reflect.StructField, fv reflect.Value) {
	var n float64
	switch fv.Kind() {
	case reflect.Int, reflect.Int64, reflect.Int32:
		n = float64(fv.Int())
	case reflect.Float64, reflect.Float32:
		n = fv.Float()
	default:
		return
	}
	if n == 0 {
		return
	}
	if lo, err := strconv.ParseFloat(f.Tag.Get("min"), 64); err == nil && n < lo {
		w.add(field, "must be at least %s; it is %s", f.Tag.Get("min"), strconv.FormatFloat(n, 'f', -1, 64))
	}
	if hi, err := strconv.ParseFloat(f.Tag.Get("max"), 64); err == nil && n > hi {
		w.add(field, "must be at most %s; it is %s", f.Tag.Get("max"), strconv.FormatFloat(n, 'f', -1, 64))
	}
}

func (w *walker) nested(field string, fv reflect.Value) {
	switch fv.Kind() {
	case reflect.Pointer:
		if !fv.IsNil() {
			w.walk(field, fv.Elem())
		}
	case reflect.Struct:
		w.walk(field, fv)
	case reflect.Slice:
		for i := range fv.Len() {
			w.nested(fmt.Sprintf("%s[%d]", field, i), fv.Index(i))
		}
	}
}

func (w *walker) ruleSpec(field string, fv reflect.Value) {
	if fv.Kind() != reflect.Pointer || fv.IsNil() {
		return
	}
	rule := fv.Elem()
	var names []string
	for _, n := range []string{"Columns", "Amount", "Code", "Merchant"} {
		names = append(names, columnNames(rule.FieldByName(n))...)
	}
	w.columns(field, roleAny, names)
}

func columnNames(fv reflect.Value) []string {
	switch fv.Kind() {
	case reflect.String:
		return []string{fv.String()}
	case reflect.Slice:
		out := make([]string, 0, fv.Len())
		for i := range fv.Len() {
			if fv.Index(i).Kind() == reflect.String {
				out = append(out, fv.Index(i).String())
			}
		}
		return out
	case reflect.Map:
		var out []string
		for _, k := range fv.MapKeys() {
			if fv.MapIndex(k).Kind() == reflect.String {
				out = append(out, fv.MapIndex(k).String())
			}
		}
		slices.Sort(out)
		return out
	}
	return nil
}

func (w *walker) columns(field, role string, names []string) {
	if !w.known {
		return
	}
	for _, c := range names {
		if c == "" {
			continue
		}
		typ, ok := w.types(w.table, c)
		switch {
		case !ok:
			w.add(field, "column %s is not in %s", c, w.table)
		case role == roleTime && !timeType.MatchString(strings.ToLower(typ)):
			w.add(field, "column %s of %s holds %s values, and %s needs a date or time column", c, w.table, typ, fieldWords(field))
		case role == roleNumber && !numberType.MatchString(strings.ToLower(typ)):
			w.add(field, "column %s of %s holds %s values, and %s needs a number column", c, w.table, typ, fieldWords(field))
		}
	}
}

// fieldWords names a settings field for a reason: "blocks.data.settings.time" reads "the data block's time".
func fieldWords(field string) string {
	parts := strings.Split(field, ".")
	if len(parts) < 4 {
		return field
	}
	return "the " + parts[1] + " block's " + strings.Join(parts[3:], " ")
}
