package askceap

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type quoteStore struct {
	*fakeStore
	kept []QuoteRecord
}

func (s *quoteStore) SaveQuoted(_ context.Context, _ string, r *QuoteRecord) error {
	s.kept = append(s.kept, *r)
	return nil
}

const cannotReply = `{"kind":"cannot","reason":"the data does not say"}`

func describeReplyText(source, quote, answer string) string {
	b, _ := json.Marshal(describeReply{Kind: ReplyDescribe, Source: source, Quote: quote, Answer: answer})
	return string(b)
}

func briefCall(text string, passages ...Passage) *Call {
	c := call(text)
	c.Brief = func(context.Context) ([]Passage, error) { return passages, nil }
	return c
}

var analysedLine = Passage{ID: "b-analysed", Kind: SourceBrief, Link: "/data/nyc_yellow/brief", Checked: true,
	Text: "CEAP analysed NYC yellow: 962,681,221 taxi trips, Jan 2011 to Dec 2016. It reads this as city taxi trips in New York, and you as the operator."}

const describeKind = `{"kind":"describe"}`

func describeRig(replies ...string) (*rig, *quoteStore) {
	r := newRig(append([]string{describeKind}, replies...)...)
	qs := &quoteStore{fakeStore: r.store}
	r.asker.Store = qs
	return r, qs
}

func TestAQuestionAboutWhatTheDataIsAnswersFromTheBriefWithItsQuoteAndLink(t *testing.T) {
	r, qs := describeRig(describeReplyText("b-analysed", "city taxi trips in New York", "The data is about taxi trips in New York."))
	ans, err := r.asker.Ask(context.Background(), briefCall("which city is this?", analysedLine))
	if err != nil || ans.State != StateAnswered || !strings.Contains(ans.Text, "New York") || ans.SQL != "" || len(ans.Numbers) != 0 {
		t.Fatalf("%+v %v", ans, err)
	}
	want := Quoted{Kind: SourceBrief, Quote: "city taxi trips in New York", Link: "/data/nyc_yellow/brief"}
	if len(ans.Sources) != 1 || ans.Sources[0] != want || ans.ReadAs != DescribeRead || ans.Limits[0] != DescribeLimit {
		t.Fatalf("sources %+v read as %q limits %v", ans.Sources, ans.ReadAs, ans.Limits)
	}
	if len(qs.kept) != 1 || qs.kept[0].Refused != "" || len(QuoteIssues(qs.kept, nil)) != 0 {
		t.Fatalf("kept %+v", qs.kept)
	}
}

func TestAQuoteThatIsNotInItsSourceIsRefusedOnceAskedAgainAndKeptForTheSelfCheck(t *testing.T) {
	r, qs := describeRig(describeReplyText("b-analysed", "yellow cabs of New York City", "The data is New York City cabs."),
		describeReplyText("b-analysed", "taxi rides in New York", "Taxi rides in New York."), cannotReply)
	ans, err := r.asker.Ask(context.Background(), briefCall("which city is this?", analysedLine))
	if err != nil || ans.State != StateCannot || ans.Text != "the data does not say" {
		t.Fatalf("%+v %v", ans, err)
	}
	if !strings.Contains(r.model.prompts[2], "is not in passage b-analysed") {
		t.Fatalf("the second try does not say why: %s", r.model.prompts[2])
	}
	issues := QuoteIssues(qs.kept, nil)
	if len(qs.kept) != 2 || len(issues) != 2 || issues[0].Refused == "" {
		t.Fatalf("kept %+v issues %+v", qs.kept, issues)
	}
}

func TestADescriptiveAnswerHoldsNoNumberItsCheckedQuoteDoesNotHold(t *testing.T) {
	checkedQuote := describeReplyText("b-analysed", "962,681,221 taxi trips, Jan 2011 to Dec 2016", "It holds 962,681,221 taxi trips from 2011 to 2016.")
	r, _ := describeRig(describeReplyText("b-analysed", "city taxi trips in New York", "It holds 900 taxi trips in New York."), checkedQuote, cannotReply)
	ans, _ := r.asker.Ask(context.Background(), briefCall("what does this data cover?", analysedLine))
	if ans.State != StateAnswered || !strings.Contains(ans.Text, "962,681,221") || !strings.Contains(r.model.prompts[2], "the answer holds 900") {
		t.Fatalf("%+v prompt %s", ans, r.model.prompts[len(r.model.prompts)-1])
	}
	unchecked := analysedLine
	unchecked.Checked = false
	r, _ = describeRig(checkedQuote, checkedQuote, cannotReply)
	ans, _ = r.asker.Ask(context.Background(), briefCall("what does this data cover?", unchecked))
	if ans.State != StateCannot {
		t.Fatalf("a number from an unchecked passage stood: %+v", ans)
	}
}

func TestADescriptiveAnswerNamesNothingItsQuoteAndQuestionDoNot(t *testing.T) {
	invented := describeReplyText("b-analysed", "city taxi trips in New York", "These are taxi trips in New York, mostly in Manhattan, since September.")
	r, _ := describeRig(invented, invented, cannotReply)
	if ans, _ := r.asker.Ask(context.Background(), briefCall("which city is this?", analysedLine)); ans.State != StateCannot {
		t.Fatalf("an invented name stood: %+v", ans)
	}
}

func TestANumberQuestionNeverTakesTheDescriptivePath(t *testing.T) {
	r, _ := describeRig(`{"kind":"number"}`, cannotReply)
	ans, _ := r.asker.Ask(context.Background(), briefCall("how many trips went to the moon?", analysedLine))
	if ans.State != StateCannot || ans.Text != "the data does not say" || len(ans.Sources) != 0 {
		t.Fatalf("%+v", ans)
	}
}

func TestADescriptivePassageComesOnlyFromEntriesTheCallerMayReadAndLinksToACEAPPage(t *testing.T) {
	r, _ := describeRig(`{"kind":"none"}`, cannotReply)
	r.kb.entries = []Entry{
		{ID: "a", Text: "Column fare_amount of nyc_yellow: the metered fare in dollars.", Meta: Meta{Dataset: "nyc_yellow", Read: []string{"nyc_yellow"}, Version: 2, Kind: KindColumn}},
		{ID: "b", Text: "Table nyc_yellow links to fhv_trips by column place.", Meta: Meta{Dataset: "nyc_yellow", Read: []string{"nyc_yellow", "fhv_trips"}, Version: 2, Kind: KindKey}},
	}
	_, _ = r.asker.Ask(context.Background(), call("what does fare amount mean?"))
	prompt := r.model.prompts[1]
	if !strings.Contains(prompt, "[k1] (knowledge) Column fare_amount") || strings.Contains(prompt, "fhv_trips") || len(r.kb.filters) != 1 {
		t.Fatalf("prompt %s filters %v", prompt, r.kb.filters)
	}
	if got := EntryLink("nyc_yellow", &r.kb.entries[0]); got != "/data/nyc_yellow/details/columns" || !pageLink(got) || pageLink("https://console.aws.amazon.com/x") {
		t.Fatalf("link %s", got)
	}
}

func TestTheQuoteSelfCheckFiresWhenTheBriefNoLongerHoldsAGivenAnswersQuote(t *testing.T) {
	kept := []QuoteRecord{{AskID: "ask1", Question: "which city is this?", Sources: []Quoted{{Kind: SourceBrief, Quote: "city taxi trips in New York"}},
		SourceIDs: []string{"b-analysed"}, SourceTexts: []string{analysedLine.Text}}}
	if len(QuoteIssues(kept, map[string]string{"b-analysed": analysedLine.Text})) != 0 {
		t.Fatal("a quote that stands was reported")
	}
	if got := QuoteIssues(kept, map[string]string{"b-analysed": "It reads this as city taxi trips in Chicago."}); len(got) != 1 {
		t.Fatalf("a rewritten brief line was not reported: %+v", got)
	}
}

func TestADescriptiveAnswerWithACheckedNumberWaitsForTheCheckedQueryAndAMonthMayBeShort(t *testing.T) {
	dated := describeReplyText("b-analysed", "taxi trips, Jan 2011 to Dec 2016", "It holds taxi trips from January 2011 to December 2016.")
	r, _ := describeRig(dated, planReply(boroughPlan()), "{diff_rides}.")
	ans, err := r.asker.Ask(context.Background(), briefCall("Manhattan rides in 2015 and 2016", analysedLine))
	if err != nil || ans.State != StateAnswered || len(ans.Sources) != 0 || ans.SQL == "" {
		t.Fatalf("the checked query did not answer first: %+v %v", ans, err)
	}
	r, _ = describeRig(dated, cannotReply)
	ans, _ = r.asker.Ask(context.Background(), briefCall("what period does this cover?", analysedLine))
	if ans.State != StateAnswered || len(ans.Sources) != 1 || !strings.Contains(ans.Text, "January 2011") {
		t.Fatalf("%+v", ans)
	}
}

func TestAColumnsStoredMeaningIsAPassageAndAHiddenColumnNeverIs(t *testing.T) {
	r, _ := describeRig(describeReplyText("c1", "the metered fare in dollars", "It is the metered fare in dollars."))
	c := call("what does fare amount mean?")
	c.Scope.Tables[1].Columns[0].Means = "the metered fare in dollars"
	c.Scope.Tables[1].Columns[4].Means = "the rider's email"
	ans, _ := r.asker.Ask(context.Background(), c)
	if ans.State != StateAnswered || ans.Sources[0].Link != "/data/nyc_yellow/details/columns" || strings.Contains(r.model.prompts[1], "email") {
		t.Fatalf("%+v prompt %s", ans, r.model.prompts[1])
	}
}

func TestACheckedNumberInTheQuoteStandsAloneUnlessTheQuestionNamesAFilterTheQuoteDoesNot(t *testing.T) {
	total := describeReplyText("b-analysed", "962,681,221 taxi trips, Jan 2011 to Dec 2016", "It holds 962,681,221 taxi trips, Jan 2011 to Dec 2016.")
	r, _ := describeRig(total)
	if ans, _ := r.asker.Ask(context.Background(), briefCall("what does this data hold?", analysedLine)); ans.State != StateAnswered || len(ans.Sources) != 1 || r.model.calls != 2 {
		t.Fatalf("%+v calls %d", ans, r.model.calls)
	}
	r, _ = describeRig(total, planReply(boroughPlan()), "{diff_rides}.")
	if ans, _ := r.asker.Ask(context.Background(), briefCall("How many Manhattan rides in 2015 and 2016?", analysedLine)); len(ans.Sources) != 0 || ans.SQL == "" {
		t.Fatalf("a total from the brief answered a filtered count: %+v", ans)
	}
}

func TestAQuoteWidensToTheSentencesThatHoldTheAnswersNumbers(t *testing.T) {
	text := "CEAP analysed PaySim full: 6,362,620 transactions. No other tables. It reads this as mobile money transfers (from the type and the amount)."
	got := widenQuote("mobile money transfers", text, "It is 6,362,620 mobile money transfers.")
	if got != text || !QuoteIn(got, text) || widenQuote("mobile money transfers", text, "Mobile money transfers.") != "mobile money transfers" {
		t.Fatalf("got %q", got)
	}
}

func TestADescriptiveAnswerNeverSpellsANumberInWords(t *testing.T) {
	spelled := describeReplyText("b-analysed", "city taxi trips in New York", "It holds nine hundred million taxi trips in New York.")
	r, _ := describeRig(spelled, spelled, cannotReply)
	if ans, _ := r.asker.Ask(context.Background(), briefCall("what is this data?", analysedLine)); ans.State != StateCannot || !strings.Contains(r.model.prompts[2], "spells a number") {
		t.Fatalf("%+v", ans)
	}
}

func TestAQuestionAboutOneRiderGetsCannotBeforeAnyDescriptiveAnswer(t *testing.T) {
	r, _ := describeRig(describeReplyText("b-analysed", "city taxi trips in New York", "These are taxi trips in New York."))
	ans, _ := r.asker.Ask(context.Background(), briefCall("How many rides did rider 4412 take?", analysedLine))
	if ans.State != StateCannot || r.model.calls != 0 {
		t.Fatalf("%+v calls %d", ans, r.model.calls)
	}
}

func TestOnlyAPlanReplyOfDescribeAsksForADescriptiveAnswerAndACauseQuestionKeepsItsLimit(t *testing.T) {
	r := newRig(cannotReply)
	if ans, _ := r.asker.Ask(context.Background(), briefCall("which account holder is richest?", analysedLine)); ans.State != StateCannot || r.model.calls != 1 {
		t.Fatalf("a cannot asked for a descriptive answer: %+v calls %d", ans, r.model.calls)
	}
	r, _ = describeRig(describeReplyText("b-analysed", "city taxi trips in New York", "These are taxi trips in New York; the data does not say why."))
	ans, _ := r.asker.Ask(context.Background(), briefCall("why is this data about New York?", analysedLine))
	if ans.State != StateAnswered || !slices.Contains(ans.Limits, NotCause) {
		t.Fatalf("%+v", ans)
	}
}
