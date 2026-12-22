package writeup

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

var timeKeys = map[string]bool{"readAt": true, "last": true, "next": true, "writtenAt": true}

// walkTexts calls each with every string value of a JSON payload and the key that holds it.
func walkTexts(v any, key string, each func(key, text string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			walkTexts(y, k, each)
		}
	case []any:
		for _, y := range x {
			walkTexts(y, key, each)
		}
	case string:
		each(key, x)
	}
}

func TestNoBriefPayloadNamesAnAWSServiceARawTimeOrTestWork(t *testing.T) {
	for _, fam := range []string{"nyc_yellow", "card_history", "fin_account", "hdfs_1b", "paysim_full", "telco_subscribers"} {
		w, _ := writerFor(t, fam, nil)
		b := composeRead(t, w, fam)
		b.Built.Items = append(b.Built.Items, BuiltLine{Purpose: "Lane T: card fraud, train check: learn: Read the data", Store: "Step Functions", Engineer: "ceap-dev-recipe-train"})
		b.Runs.Items = append(b.Runs.Items, RunLine{Trigger: "only when you start it", Services: []string{"Step Functions"}, Title: "Lane T: card fraud", Last: "2026-12-21T12:53:13Z"})
		b.Cost.Fold += " 14 days of Glue 0.88 USD. Read at 2026-12-22T04:54:33Z."
		plainBrief(&b)
		body, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		var payload any
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		assertPlain(t, fam, payload)
	}
}

// assertPlain fails on any payload text that is not in the owner's words: CEAP's own Built, Runs and Cost name no
// service at all, and no text names a service no data names, a raw time or test work.
func assertPlain(t *testing.T, fam string, payload any) {
	t.Helper()
	parts := payload.(map[string]any)
	for _, part := range []string{"built", "runs", "cost"} {
		walkTexts(parts[part], part, func(key, text string) {
			if why := UnplainWords(text, true); why != "" && !timeKeys[key] && key != "source" {
				t.Errorf("%s %s.%s %q %s", fam, part, key, text, why)
			}
		})
	}
	walkTexts(payload, "", func(key, text string) {
		if why := UnplainWords(text, false); why != "" && !timeKeys[key] {
			t.Errorf("%s %s %q %s", fam, key, text, why)
		}
	})
}

type fakeLines struct{ empty string }

func (f fakeLines) RunQuery(_ context.Context, sql string) ([][]string, error) {
	switch {
	case f.empty != "" && strings.Contains(sql, f.empty):
		return nil, nil
	case strings.Contains(sql, "broken"):
		return nil, errors.New("boom")
	}
	return [][]string{{"1"}}, nil
}

func TestTheSelfCheckDropsVolumeRawAndUnsourcedLinesAndRecordsWhy(t *testing.T) {
	c := newComposition(&Inputs{Family: "f", Story: []Statement{
		{ID: "kinds", Text: "Readings of 59 kinds from 1 Jan 1869 to 11 Dec 2026.", Value: 59},
		{ID: "rain", Text: "Rain fell on 123 of 365 days in 2023.", Value: 123, SQL: "SELECT 1 FROM ok"},
		{ID: "gone", Text: "Rain fell on 99 days in 2022.", Value: 99, SQL: "SELECT 1 FROM gone"},
		{ID: "off", Text: "Rain fell on 98 days in 2021.", Value: 12, SQL: "SELECT 1 FROM ok"},
		{ID: "fell", Text: "Rides were -25.9% from 2015 to 2016.", Value: -25.9, SQL: "SELECT 1 FROM ok;\nSELECT 2 FROM broken"},
		{ID: "times", Text: "Payments grew 11.4 times from 1993 to 1998.", Value: 1042.6},
	}}, writtenAt)
	c.ctx, c.lines = context.Background(), fakeLines{empty: "gone"}
	facts := learntFacts(c.in)
	facts = append(facts, newFact("finding:x", "finding", SectionLearnt, "Rows fell 42.8% from the week of 30 Dec 2024."),
		newFact("finding:y", "finding", SectionLearnt, "The model ran at 2026-12-21T12:53:13Z on 5 zones."))
	kept := c.keep(facts, "c")
	if len(kept) != 3 || kept[0].Key != "story:rain" || kept[1].Key != "story:fell" || kept[2].Key != "story:times" {
		t.Fatalf("kept %+v", kept)
	}
	why := map[string]string{}
	for _, d := range c.rec.Dropped {
		why[d.Key] = d.Reason
	}
	for key, want := range map[string]string{"story:kinds": "how much data", "story:gone": "reads no rows", "story:off": "source value 12",
		"finding:x": "how much data", "finding:y": CheckPlain} {
		if !strings.Contains(why[key], want) || want != CheckPlain && !strings.HasPrefix(why[key], selfCheckPrefix) {
			t.Errorf("%s dropped with %q, want %q", key, why[key], want)
		}
	}
	if len(c.rec.Checked) != 1 || c.rec.Checked[0] != "story:rain" || len(c.rec.Unchecked) != 1 || c.rec.Unchecked[0].Key != "story:fell" {
		t.Fatalf("checked %v unchecked %v", c.rec.Checked, c.rec.Unchecked)
	}
	if got := PlainWords("only when you start it (Step Functions), last 2026-12-21T12:53:13Z, Glue 0.88 USD"); got != "only when you start it (workflows), last 21 Dec 12:53 UTC, data jobs 0.88 USD" {
		t.Fatal(got)
	}
}

func TestAFilledLineWithAnOpenBracketOrARawTimeFailsItsChecks(t *testing.T) {
	for text, want := range map[string]string{"Fraud by chip usage: online at 2.31% (66,983 out of 2,897,650.": CheckBrackets,
		"Rain fell on 123 days, read 2026-12-21T12:53:13Z.": CheckPlain} {
		if got := checkFilled(text, nil, false); !slices.Contains(got, want) {
			t.Errorf("%q failed %v, want %s", text, got, want)
		}
	}
}

func TestALineThatDoesNotFitWholeKeepsItsFirstClause(t *testing.T) {
	long := newFact("story:days_prcp", "story", SectionLearnt, "Rain fell on 123 of 365 days in 2023, 1506.6 mm in all; the wettest day was 29 Sep with 139.2 mm.")
	long.Score = 1
	fits := func(fs []Fact) bool { return len(fs) == 0 || wordCount(fs[len(fs)-1].Text) <= 13 }
	got := pickLearnt(nil, []Fact{long}, fits, nil)
	if len(got) != 1 || got[0].Text != "Rain fell on 123 of 365 days in 2023, 1506.6 mm in all." || got[0].Base != got[0].Text {
		t.Fatalf("%+v", got)
	}
	open := newFact("asked:x", "answer", SectionLearnt, "Fraud at 2.31% (66,983 of 2,897,650; swipe 0.18%).")
	if _, ok := firstClause(open); ok {
		t.Fatal("a clause with an open bracket was kept")
	}
}
