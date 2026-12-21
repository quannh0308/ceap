package writeup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func profiled(t testing.TB, family string) []Table {
	in, _, _, _ := loadFixture(t, family)
	return in.Tables
}

func TestTheMainTableIsTheUniqueKeyOtherTablesReferenceMost(t *testing.T) {
	for fam, want := range map[string]string{"fin_account": "fin_account", "telco_subscribers": "telco_subscribers", "nyc_yellow": "nyc_yellow", "card_history": "card_history"} {
		in, _, _, _ := loadFixture(t, fam)
		if got := MainTable(in.Tables, in.StoryTable).Name; got != want {
			t.Errorf("%s: main table %s, want %s", fam, got, want)
		}
	}
}

func TestTheMainTableReadsThePkColumnNotTheConfirmedKey(t *testing.T) {
	tables := profiled(t, "fin_account")
	for i := range tables {
		tables[i].Columns = slices.DeleteFunc(slices.Clone(tables[i].Columns), func(c Column) bool { return c.Name == "pk" && tables[i].Name == "fin_account" })
	}
	if got := MainTable(tables, "fin_trans").Name; got == "fin_account" {
		t.Fatalf("without its pk column fin_account's confirmed key is not unique, yet it was picked")
	}
}

func TestTheMainTableFallsBackToTheStoryThenTheMostRows(t *testing.T) {
	tables := []Table{{Name: "a", Rows: 10}, {Name: "b", Rows: 30}, {Name: "c", Rows: 20}}
	if got := MainTable(tables, "c").Name; got != "c" {
		t.Fatalf("no unique key: %s, want the story table c", got)
	}
	if got := MainTable(tables, "").Name; got != "b" {
		t.Fatalf("no story: %s, want b with the most rows", got)
	}
	tied := []Table{
		{Name: "x_one", Rows: 5, Key: "one_id", Columns: []Column{{"one_id", 5}}},
		{Name: "x_two", Rows: 9, Key: "two_id", Columns: []Column{{"two_id", 9}}},
		{Name: "x_ref", Rows: 50, Columns: []Column{{"one_id", 5}, {"two_id", 9}}},
	}
	if got := MainTable(tied, "").Name; got != "x_two" {
		t.Fatalf("a tie: %s, want x_two with more rows", got)
	}
	if got := MainTable(tied, "x_one").Name; got != "x_one" {
		t.Fatalf("a tie with a story table: %s, want x_one", got)
	}
}

func TestSlotsHoldEveryNumberAndDirection(t *testing.T) {
	for _, text := range []string{
		"Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805). These are matched rides, not demand.",
		"On weekdays, trips move at 10.5 mph at 9:00 against 25.0 mph at 5:00. This is taxi trip speed, not road speed.",
		"The fraud rate by chip usage, highest first: Online Transaction 2.31% (66,983 of 2,897,650).",
		"Transactions rose 364.7% from Dec 1999.",
		"Fare per mile went from 3.50 USD in 2012-08 to 4.13 USD in 2012-09 (+18.1%).",
		"Extra is above 0 on weekday rides 16:00 to 19:59 and not at the same weekend hours.",
	} {
		s := cutSlots("f1", text)
		outside := anyBraces.ReplaceAllString(s.Template, "")
		if hasDigit.MatchString(outside) || directionWords.MatchString(outside) {
			t.Errorf("%q leaves %q outside its slots", text, outside)
		}
		if got := fillCode(s.Template, s.Slots); got != text {
			t.Errorf("filled %q, want %q", got, text)
		}
	}
	s := cutSlots("f1", "Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805).")
	if len(s.Slots) != 1 || s.Slots[0].Phrase != "fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805)" {
		t.Fatalf("slots %+v", s.Slots)
	}
	if s := cutSlots("f1", "Extra is above 0 on weekday rides."); len(s.Slots) != 1 || s.Slots[0].Phrase != "above 0" {
		t.Fatalf("a comparison word stays with its number: %+v", s.Slots)
	}
}

func TestASmallPersonalGroupKeepsOnlyItsCount(t *testing.T) {
	text, personal, group := baseText("7 of 6,139 cards look unusual; 4 of them hold is fraud rows.")
	if text != "7 of 6,139 cards look unusual." || !personal || group != 7 {
		t.Fatalf("%q personal %v group %d", text, personal, group)
	}
	if _, personal, _ := baseText("21 of 6,139 cards look unusual."); personal {
		t.Fatal("a group of 21 is not small")
	}
}

func TestAStoredTextThatFailsTheChecksIsDropped(t *testing.T) {
	w, blobs := writerFor(t, "nyc_yellow", nil)
	composeRead(t, w, "nyc_yellow")
	s := stored(t, blobs, "nyc_yellow")
	if !slices.ContainsFunc(s.Dropped, func(d Dropped) bool { return d.Key == "asked:model_taxi-tip" && strings.Contains(d.Reason, CheckID) }) {
		t.Fatalf("the taxi-tip answer names columns and must be dropped: %+v", s.Dropped)
	}
}

func stored(t testing.TB, blobs memBlobs, family string) Stored {
	t.Helper()
	var s Stored
	if err := json.Unmarshal(blobs[WriteupPrefix+family+"|"+LatestSK], &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// partWords counts each part of a brief the way the Summary shows it at 1280 px with its folds closed.
func partWords(b Brief, note string) map[string]int {
	return map[string]int{
		PartHeading:     wordCount("CEAP's brief"),
		SectionAnalysed: analysedWords(b.Analysed.Text, b.Analysed.Domain.State),
		SectionLearnt:   learntWords(b.Learnt),
		PartBuilt:       wordCount(b.Built.Text) + moreControl,
		PartRuns:        wordCount(b.Runs.Text) + moreControl,
		PartCost:        wordCount(b.Cost.Text) + moreControl,
		SectionSuggests: suggestsWords(b.Suggests, note),
		PartVersion:     wordCount(b.Version),
	}
}

func TestEveryPartKeepsItsBudgetOnTheSixFamilies(t *testing.T) {
	for _, withModel := range []bool{false, true} {
		for _, fam := range proofFamilies {
			var conv *fakeConverser
			if withModel {
				conv = &fakeConverser{}
			}
			w, blobs := writerFor(t, fam, conv)
			b := composeRead(t, w, fam)
			t.Logf("%s model=%v: %d words", fam, withModel, checkBudgets(t, fam, partWords(b, stored(t, blobs, fam).Note)))
		}
	}
}

func checkBudgets(t *testing.T, fam string, parts map[string]int) int {
	t.Helper()
	total := 0
	for part, n := range parts {
		total += n
		if n > Budgets[part] {
			t.Errorf("%s: %s has %d words, budget %d", fam, part, n, Budgets[part])
		}
	}
	if total > 260 {
		t.Errorf("%s: %d words, over 260", fam, total)
	}
	return total
}

func TestTheModelsWordsAreKeptWhenTheyPass(t *testing.T) {
	conv := &fakeConverser{}
	w, blobs := writerFor(t, "nyc_yellow", conv)
	composeRead(t, w, "nyc_yellow")
	s := stored(t, blobs, "nyc_yellow")
	if len(conv.requests) != 1 || len(s.Template) != 0 {
		t.Fatalf("calls %d, template sections %v", len(conv.requests), s.Template)
	}
	if s.Usage.Calls != 1 || s.Usage.In != 4000 || s.Usage.Out != 600 || s.USD <= 0 {
		t.Fatalf("usage %+v, %.4f USD", s.Usage, s.USD)
	}
}

func TestOneRepairThenTheTemplate(t *testing.T) {
	digit := func(req request) string {
		return mutate(req, SectionLearnt, 0, func(s string) string { return s + " Up 3 times." })
	}
	conv := &fakeConverser{replies: []func(request) string{digit, echo}}
	w, blobs := writerFor(t, "nyc_yellow", conv)
	composeRead(t, w, "nyc_yellow")
	s := stored(t, blobs, "nyc_yellow")
	if len(conv.requests) != 2 || conv.requests[1].Repair == nil || !slices.Contains(conv.requests[1].Repair.Failed[SectionLearnt], checkHelp[CheckDigit]) || len(s.Template) != 0 {
		t.Fatalf("calls %d, template %v", len(conv.requests), s.Template)
	}
	conv = &fakeConverser{replies: []func(request) string{digit, digit}}
	w, blobs = writerFor(t, "nyc_yellow", conv)
	composeRead(t, w, "nyc_yellow")
	if s := stored(t, blobs, "nyc_yellow"); len(conv.requests) != 2 || !slices.Equal(s.Template, []string{SectionLearnt}) {
		t.Fatalf("calls %d, template %v", len(conv.requests), s.Template)
	}
}

func TestABedrockFailureLeavesTheTemplateBrief(t *testing.T) {
	for _, conv := range []*fakeConverser{{fail: true}, nil} {
		w, blobs := writerFor(t, "card_history", conv)
		b := composeRead(t, w, "card_history")
		if s := stored(t, blobs, "card_history"); len(s.Template) != 3 || b.Analysed.Text == "" || len(b.Learnt) == 0 || len(b.Suggests) == 0 {
			t.Fatalf("template %v, brief %+v", s.Template, b)
		}
	}
}

func TestAnUnpricedModelIsNeverCalled(t *testing.T) {
	conv := &fakeConverser{}
	w, _ := writerFor(t, "nyc_yellow", conv)
	w.Model = "us.anthropic.claude-unknown-9"
	composeRead(t, w, "nyc_yellow")
	if len(conv.requests) != 0 {
		t.Fatal("an unpriced model cannot pass the writeup cap")
	}
}

func TestThePracticeShowsItsStateAndSource(t *testing.T) {
	w, _ := writerFor(t, "nyc_yellow", nil)
	b := composeRead(t, w, "nyc_yellow")
	i := slices.IndexFunc(b.Learnt, func(it Item) bool { return it.Practice != nil })
	if i < 0 || b.Learnt[i].Practice.Data != DataInForce || b.Learnt[i].Practice.Setter != SetterNotYou || b.Learnt[i].Source == nil {
		t.Fatalf("learnt %+v", b.Learnt)
	}
	if !strings.Contains(b.Learnt[i].ReadAs, "Says nothing") || !strings.Contains(b.Learnt[i].ReadAs, "In force") {
		t.Fatalf("the fold must say each check's result: %q", b.Learnt[i].ReadAs)
	}
	if Chip(b.Learnt[i].Practice) != "In force · Not your call" {
		t.Fatalf("chip %q", Chip(b.Learnt[i].Practice))
	}
}

func TestAPriceSuggestionNamesThePriceSetterWithItsChipAndSource(t *testing.T) {
	in, _, _, _ := loadFixture(t, "nyc_yellow")
	facts := suggestFacts(&in)
	j := slices.IndexFunc(facts, func(f Fact) bool { return f.Action.ID == "set_price" })
	if j < 0 || facts[j].Practice == nil || facts[j].Source == nil || facts[j].Action.Who != "the NYC Taxi and Limousine Commission" || riderFacing(facts[j].Action) {
		t.Fatalf("set_price: %+v", facts[j])
	}
	for i := 1; i < len(facts); i++ {
		if facts[i].Action.Kind != KindChore && facts[i-1].Action.Kind != KindChore && facts[i].Action.Rank < facts[i-1].Action.Rank {
			t.Fatalf("the suggestions keep the Actions page's order: %+v", facts)
		}
	}
}

func TestASuggestionsCallFollowsItsOwnerRole(t *testing.T) {
	in := Inputs{Practices: []Practice{{ID: "review_queue", Lever: "review", Data: DataNotChecked, Setter: SetterNotYou}},
		Actions: []Action{{ID: "mine", Lever: "review", Title: "Review the risky payments", Who: "you, the risk lead"},
			{ID: "theirs", Lever: "review", Title: "Review the risky payments", Who: "the fraud team", Rank: 1}}}
	facts := suggestFacts(&in)
	if len(facts) != 2 || facts[0].Practice.Setter != SetterYou || facts[1].Practice.Setter != SetterNotYou {
		t.Fatalf("setters %+v %+v", facts[0].Practice, facts[1].Practice)
	}
	if Chip(facts[0].Practice) != "Not checked · Your call" {
		t.Fatalf("chip %q", Chip(facts[0].Practice))
	}
}

func TestTheBriefIsStoredPerStateAndReadsStale(t *testing.T) {
	w, blobs := writerFor(t, "card_history", nil)
	b := composeRead(t, w, "card_history")
	if b.State != StateKey(8, map[string]int{"card_history": 8, "card_episodes": 2}) || blobs[WriteupPrefix+"card_history|"+statePrefix+b.State] == nil {
		t.Fatalf("state %s", b.State)
	}
	w.Versions = fixedVersions{"card_history": 9, "card_episodes": 2}
	b, _, err := w.ReadWrittenBrief(context.Background(), "card_history")
	if err != nil || !b.Stale || b.Reading == nil || !*b.Reading || b.Version != "Written for Card history version 8; version 9 is being read." {
		t.Fatalf("stale %v version %q err %v", b.Stale, b.Version, err)
	}
	if _, found, _ := w.ReadWrittenBrief(context.Background(), "nobody"); found {
		t.Fatal("no brief, nothing found")
	}
}

type fixedVersions map[string]int

func (f fixedVersions) ReadVersions(context.Context, string) (map[string]int, error) { return f, nil }

func TestTheBriefHasTheShapeOfTheAPI(t *testing.T) {
	w, _ := writerFor(t, "nyc_yellow", nil)
	got, _ := json.Marshal(composeRead(t, w, "nyc_yellow"))
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "web", "src", "test", "fixtures", "written-brief", "nyc_yellow.json"))
	if err != nil {
		t.Fatal(err)
	}
	var mine, theirs map[string]any
	_ = json.Unmarshal(got, &mine)
	_ = json.Unmarshal(raw, &theirs)
	for k := range theirs {
		if _, ok := mine[k]; !ok && k != "reading" {
			t.Errorf("the brief lacks %q", k)
		}
	}
	for k := range mine {
		if _, ok := theirs[k]; !ok && k != "reading" {
			t.Errorf("the brief has %q, which the API does not", k)
		}
	}
}

func TestTheLiveParts(t *testing.T) {
	_, b, r, c := loadFixture(t, "nyc_yellow")
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	if p := builtPart(b, true, now); !strings.HasPrefix(p.Text, "Built 5 tables in S3 Tables (") || p.Fold != "Size from 19 Dec." {
		t.Fatalf("built %q fold %q", p.Text, p.Fold)
	}
	if p := runsPart(r, true); !strings.Contains(p.Text, "Next: 21 Dec.") {
		t.Fatalf("runs %q", p.Text)
	}
	if p := costPart(c, nil); p.Text != "Costs about 0.52 USD a quiet day and 2.08 USD a day over 14 days (estimates; Glue only so far)." {
		t.Fatalf("cost %q", p.Text)
	}
	if p := runsPart(Runs{}, false); p.Text != "Runs nothing on its own yet." {
		t.Fatalf("no runs %q", p.Text)
	}
}

func TestBedrockSeesNoNumberOutsideAPlaceholder(t *testing.T) {
	for _, fam := range proofFamilies {
		conv := &fakeConverser{}
		w, _ := writerFor(t, fam, conv)
		composeRead(t, w, fam)
		for _, s := range conv.requests[0].Sections {
			for _, it := range s.Items {
				if anyDigitOutside(it.Text) || directionWords.MatchString(anyBraces.ReplaceAllString(it.Text, "")) {
					t.Errorf("%s %s: Bedrock sees %q", fam, it.ID, it.Text)
				}
			}
		}
	}
}

func TestAFoldThatNamesAColumnIsLeftOut(t *testing.T) {
	if got := checkedFold("tip_amount over fare_amount", nil); got != "" {
		t.Fatalf("fold %q", got)
	}
	if got := checkedFold("rides by hour in treated and held-out zones", nil); got == "" {
		t.Fatal("a plain fold stays")
	}
	f := &Fact{Keep: []string{"effect unknown"}}
	if got := checkedFold("Extra is above 0. Effect unknown, needs a test.", f); got == "" {
		t.Fatal("a keep phrase is not a cause word")
	}
}

func TestAFamilyWithNoFactsSaysSo(t *testing.T) {
	in := Inputs{Family: "empty", Name: "Empty", Tables: []Table{{Name: "empty", Noun: "row", Rows: 5, Version: 1}}}
	w := &Writer{Inputs: fixedInputs{in}, Blobs: memBlobs{}, Now: func() time.Time { return writtenAt }}
	b := composeRead(t, w, "empty")
	if len(b.Learnt) != 1 || b.Learnt[0].Text != learntNone || len(b.Suggests) != 0 || b.Runs.Text != "Runs nothing on its own yet." {
		t.Fatalf("%+v", b)
	}
	if !strings.HasPrefix(b.Cost.Text, "Costs: CEAP could not read") || !strings.HasPrefix(b.Built.Text, "Built: CEAP has not read") {
		t.Fatalf("cost %q built %q", b.Cost.Text, b.Built.Text)
	}
}

func TestAModelSaysHowFarItsAUCCanBeTrusted(t *testing.T) {
	for auc, want := range map[float64]string{1.0: "Too good to trust before a leak check.", 0.58: "Weak: ranking only.", 0.8: ""} {
		f := modelFact(Model{Name: "m", Noun: "fraud", AUC: auc})
		if !strings.HasSuffix(f.Text, strings.TrimSpace("on held-out rows. "+want)) {
			t.Errorf("AUC %.2f: %q", auc, f.Text)
		}
	}
	in, _, _, _ := loadFixture(t, "paysim_full")
	i := slices.IndexFunc(in.Asked, func(a Answer) bool { return a.ID == "model_label-paysim_full-is_fraud" })
	if f := answerFact(&in.Asked[i]); !strings.HasSuffix(f.Text, "Too good to trust before a leak check.") {
		t.Fatalf("the paysim model answer: %q", f.Text)
	}
}

func TestTheLaneWritersReplaceTheTemplates(t *testing.T) {
	w, _ := writerFor(t, "nyc_yellow", nil)
	w.Words = LiveWords{BuiltSentence: func(Built, time.Time) string { return "Built B." }, BuiltFold: func(Built, bool) []string { return []string{"x", "y"} },
		RunsSentence: func(Runs) string { return "Runs R." }, RunsFold: func(Runs) string { return "RF" },
		CostSentence: func(Cost) string { return "Costs C." }, CostFold: func(Cost, Runs) string { return "CF" }}
	b := composeRead(t, w, "nyc_yellow")
	if b.Built.Text != "Built B." || b.Built.Fold != "x y" || b.Runs.Text != "Runs R." || b.Runs.Fold != "RF" || b.Cost.Text != "Costs C." || b.Cost.Fold != "CF" {
		t.Fatalf("%+v %+v %+v", b.Built, b.Runs, b.Cost)
	}
	if got := countWords(Count{N: 1, Words: "knowledge entries"}); got != "knowledge entry" {
		t.Fatalf("%q", got)
	}
}

func TestAQuotedNameIsOneSlot(t *testing.T) {
	s := cutSlots("s1", `Send "busy here now" guidance by zone and hour.`)
	if len(s.Slots) != 1 || s.Slots[0].Phrase != `"busy here now"` || s.Template != "Send {s1.s1} guidance by zone and hour." {
		t.Fatalf("%+v", s)
	}
}

func TestAFactKeepsItsSubjectWord(t *testing.T) {
	f := newFact("asked:peak_fee_extra", "practice", SectionLearnt, "Extra is above 0 on weekday rides 16:00 to 19:59. Effect unknown, needs a test.")
	if !slices.Contains(f.Keep, "extra") {
		t.Fatalf("keep %v", f.Keep)
	}
	if got := factChecks("there is above 0 on rides on weekdays 16:00 to 19:59. effect unknown, needs a test.", &f, false); !slices.Contains(got, CheckKeep) {
		t.Fatalf("a reply without the subject passed: %v", got)
	}
	for text, want := range map[string]string{"Rides fell 25.9%.": "rides", "The top 15 zones.": "", "12 of 265 zones.": "", "More rides.": ""} {
		if got := subjectWord(text); got != want {
			t.Errorf("%q: subject %q, want %q", text, got, want)
		}
	}
}

func TestAnalysedLeavesTheDomainColumnsToTheFoldWhenTheyDoNotFit(t *testing.T) {
	in, _, _, _ := loadFixture(t, "nyc_yellow")
	main := in.Tables[0]
	in.Domain.From = []string{"tpep_pickup_datetime", "pu_location_id", "fare_amount", "trip_distance"}
	f := analysedTemplate(&in, main)
	if n := analysedWords(f.Text, in.Domain.State); n > Budgets[SectionAnalysed] || strings.Contains(f.Text, "(from ") {
		t.Fatalf("%d words: %q", n, f.Text)
	}
	in.Domain.From = []string{"fare_amount"}
	if f := analysedTemplate(&in, main); !strings.Contains(f.Text, "(from the fare_amount)") {
		t.Fatalf("a short column list stays: %q", f.Text)
	}
}

// devNYCYellow is the nyc_yellow fixture with the traffic practice dev attaches to the two guidance actions.
func devNYCYellow(t *testing.T) (*Writer, memBlobs, *Inputs) {
	t.Helper()
	in, b, r, c := loadFixture(t, "nyc_yellow")
	in.Practices = append(in.Practices, Practice{ID: "traffic_guidance", Lever: "move", Data: DataAgrees, Setter: SetterYou,
		Source: &Source{URL: "https://support.google.com/maps/answer/7565193?hl=en", Title: "support.google.com", Quote: "check typical traffic before you drive", Read: "2026-12-19"}})
	blobs := memBlobs{}
	w := &Writer{Inputs: fixedInputs{in}, Built: fixedBuilt{b}, Runs: fixedRuns{r}, Cost: fixedCost{c}, Blobs: blobs, Now: func() time.Time { return writtenAt }}
	return w, blobs, &in
}

func TestNYCYellowSuggestsBothOwnersActionsAndThePriceTestWithinItsBudget(t *testing.T) {
	w, blobs, _ := devNYCYellow(t)
	b := composeRead(t, w, "nyc_yellow")
	note := stored(t, blobs, "nyc_yellow").Note
	if len(b.Suggests) != 3 || b.Suggests[2].ActionID != "set_price" || note != "" {
		t.Fatalf("suggests %+v, note %q", b.Suggests, note)
	}
	if got := b.Suggests[2].Text; got != "Send the NYC Taxi and Limousine Commission a peak-hour price test." {
		t.Fatalf("price test %q", got)
	}
	if n := suggestsWords(b.Suggests, note); n > Budgets[SectionSuggests] {
		t.Fatalf("suggests has %d words", n)
	}
	if b.Suggests[0].Source == nil || b.Suggests[1].Source != nil {
		t.Fatal("the shared source shows once")
	}
}

func TestAnActionCutForSpaceIsNamedInTheNote(t *testing.T) {
	w, blobs, in := devNYCYellow(t)
	i := slices.IndexFunc(in.Actions, func(a Action) bool { return a.ID == "set_price" })
	in.Actions[i].Title = "Send the price setter a peak-hour price test with the matched zone pairs, the power check and the past evidence"
	w.Inputs = fixedInputs{*in}
	b := composeRead(t, w, "nyc_yellow")
	note := stored(t, blobs, "nyc_yellow").Note
	if len(b.Suggests) != 2 || note != "2 more actions did not fit here: see Actions." {
		t.Fatalf("%d suggests, note %q", len(b.Suggests), note)
	}
	if wordCount(noteFor(1, 2)) > wordCount(noteMore) {
		t.Fatal("the cut note must fit where the nothing-more note fits")
	}
}

func TestLearntLeadsWithTheFactThatChangesWhatToDo(t *testing.T) {
	w, _ := writerFor(t, "card_history", nil)
	b := composeRead(t, w, "card_history")
	if want := "At book, magazine and newspaper sellers, 39.73% of payments were fraud"; !strings.HasPrefix(b.Learnt[0].Text, want) {
		t.Fatalf("card leads with %q", b.Learnt[0].Text)
	}
	w, _ = writerFor(t, "hdfs_1b", nil)
	b = composeRead(t, w, "hdfs_1b")
	if b.Learnt[0].Text != "The data repeats: 9 copies of one 10.6-day window. Every count here is 9 times one copy." {
		t.Fatalf("hdfs_1b leads with %q", b.Learnt[0].Text)
	}
	if b.Suggests[0].Kind != KindChore || b.Suggests[0].Text != "Remove the 8 extra copies before you read any count. You, the service owner." {
		t.Fatalf("hdfs_1b suggests first %+v", b.Suggests[0])
	}
}

func TestAChangeThatStartsInAHolidayWeekIsNotLearnt(t *testing.T) {
	if !holidayWeek("Rides fell 12.2% from the week of 29 Jun 2015.") || !holidayWeek("Rides fell from the week of 23 Nov 2015.") {
		t.Fatal("4 July and Thanksgiving weeks are holiday weeks")
	}
	if holidayWeek("Transactions rose 364.7% from the week of 6 Dec 1999.") || holidayWeek("Rides fell 12.2% from Jun 2015.") {
		t.Fatal("not holiday weeks")
	}
}

func TestThePlaybooksPlainNameReplacesTheColumnWord(t *testing.T) {
	in, _, _, _ := loadFixture(t, "nyc_yellow")
	in.Terms = map[string]string{"Extra": "The surcharge"}
	usePlainTerms(&in)
	facts := learntFacts(&in)
	if slices.ContainsFunc(facts, func(f Fact) bool { return strings.Contains(f.Text, "Extra is") }) ||
		!slices.ContainsFunc(facts, func(f Fact) bool { return strings.HasPrefix(f.Text, "The surcharge is above 0") }) {
		t.Fatal("the plain name must replace Extra")
	}
}

func TestADanglingArticleFailsAndAHyphenatedDirectionWordIsASlot(t *testing.T) {
	f := Fact{ID: "a1", Template: "It reads this as taxi trips", Text: "It reads this as taxi trips"}
	r := render("It reads this as taxi trips, and you as the .", map[string]*Fact{"a1": &f}, false)
	if !slices.Contains(r.Failed, CheckPlaceholder) {
		t.Fatalf("a sentence that ends on an article must fail: %+v", r)
	}
	s := cutSlots("t1", "Reach the customers in the highest-rate segment with a retention offer.")
	if len(s.Slots) != 1 || s.Slots[0].Phrase != "highest-rate" {
		t.Fatalf("slots %+v", s)
	}
}

func TestTheLinkingWordsPutNoArticleBeforeCEAP(t *testing.T) {
	r := render("The CEAP cannot separate it.", map[string]*Fact{}, false)
	if r.Text != "CEAP cannot separate it." {
		t.Fatalf("text %q", r.Text)
	}
}
