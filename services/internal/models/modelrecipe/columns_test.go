package modelrecipe

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestEverySettingABlockReadsHasAColumnRole fails when a block's settings gain a field the save check does not
// cover: every field, at any depth of CEAP's own settings types, says by its `col` tag how the save checks it.
func TestEverySettingABlockReadsHasAColumnRole(t *testing.T) {
	for block, s := range BlockSettings {
		checkRoles(t, block, reflect.TypeOf(s))
	}
	if _, ok := BlockSettings[BlockTarget]; !ok || len(BlockSettings) != 10 {
		t.Fatalf("BlockSettings lost a block: %d", len(BlockSettings))
	}
}

func checkRoles(t *testing.T, path string, typ reflect.Type) {
	t.Helper()
	for i := range typ.NumField() {
		f := typ.Field(i)
		tag, ok := f.Tag.Lookup("col")
		if !ok {
			t.Errorf("%s.%s has no col tag, so the save would not check it", path, f.Name)
			continue
		}
		checkRange(t, path, f)
		roles := strings.Split(tag, ",")
		for _, role := range roles {
			if !slices.Contains(columnRoles, role) {
				t.Errorf("%s.%s has an unknown col role %q", path, f.Name, role)
			}
		}
		if slices.Contains(roles, roleNested) {
			checkRoles(t, path+"."+f.Name, structOf(f.Type))
		}
	}
}

func checkRange(t *testing.T, path string, f reflect.StructField) {
	t.Helper()
	k := structOf(f.Type).Kind()
	if k < reflect.Int || k > reflect.Float64 || f.Type.Kind() == reflect.Map {
		return
	}
	if _, ok := f.Tag.Lookup("min"); !ok {
		t.Errorf("%s.%s is a number with no min tag, so the save would not check its range", path, f.Name)
	}
}

func structOf(typ reflect.Type) reflect.Type {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	return typ
}

func subsTypes(table, column string) (string, bool) {
	cols := map[string]map[string]string{"subs": {"id": "string", "plan": "string", "joined": "timestamp", "fee": "double", "region": "string"}}
	c, ok := cols[table]
	if !ok {
		return "", false
	}
	if column == "" {
		return "", true
	}
	typ, ok := c[column]
	return typ, ok
}

func TestColumnProblemsReadTheProfileForEverySettingAtAnyDepth(t *testing.T) {
	types := subsTypes
	r := Recipe{RecipeID: "subs-leave", Table: "subs", Blocks: map[string]Block{
		BlockData:     {Source: SourcePrompt, Version: 1, Settings: rawSettings(DataSettings{Key: []string{"id"}, Time: "plan", History: map[string]string{"key": "gone"}})},
		BlockFeatures: {Source: SourceDefault, Version: 1, Settings: rawSettings(FeatureSettings{Numbers: []string{"fee", "region"}, Inputs: []Feature{{InputKind: InputText}}})},
		BlockFilter:   {Source: SourceDefault, Version: 1, Settings: rawSettings(FilterSettings{Rules: []NamedRule{{Name: "adults"}}})},
		BlockSelect:   {Source: SourceCode, Version: 1, Settings: rawSettings(SelectSettings{Group: "nowhere"})},
	}}
	var all []string
	for _, p := range ColumnProblems(r, types) {
		all = append(all, p.String())
	}
	words := strings.Join(all, "; ")
	for _, want := range []string{
		"blocks.data.settings.time: column plan of subs holds string values, and the data block's time needs a date or time column",
		"blocks.data.settings.history: column gone is not in subs",
		"blocks.features.settings.numbers: column region of subs holds string values, and the features block's numbers needs a number column",
		"blocks.features.settings.inputs[0].column: is required",
		"blocks.filter.settings.rules[0].rule: is required",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("missing %q in %s", want, words)
		}
	}
	if strings.Contains(words, "select") || strings.Contains(words, "fee") || strings.Contains(words, ": column id") {
		t.Errorf("an app's block or a fitting column was refused: %s", words)
	}
	derived := r
	derived.Table = "zone_hours"
	derived.Blocks = map[string]Block{BlockData: r.Blocks[BlockData]}
	if got := ColumnProblems(derived, types); len(got) != 0 {
		t.Errorf("a table the profile does not know was checked: %v", got)
	}
}
