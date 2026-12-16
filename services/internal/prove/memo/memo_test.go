package memo

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

type fakePins struct{ err error }

func (f fakePins) Derived(_ context.Context, label, formula string, inputs []string, value float64) (pin.Pin, error) {
	p := pin.Pin{Kind: pin.KindDerived, Label: label, Formula: formula, Inputs: inputs, Value: &value}
	p.ID = pin.Hash(&p)
	return p, f.err
}

func (f fakePins) DerivedNote(ctx context.Context, label, formula string, inputs []string, value float64, params map[string]string) (pin.Pin, error) {
	p, err := f.Derived(ctx, label, formula, inputs, value)
	p.Params = params
	return p, err
}

type fakeConv struct {
	reply string
	err   error
	asked string
}

func (f *fakeConv) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.asked = in.Messages[0].Content[0].(*types.ContentBlockMemberText).Value
	if f.err != nil {
		return nil, f.err
	}
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: f.reply}}}}}, nil
}

func num(id byte, label string, v float64, unit string) Number {
	return Number{Pin: strings.Repeat(string(id), 64), Label: label, Value: v, Unit: unit, Text: FormatValue(v, unit)}
}

var now = time.Date(2026, 12, 15, 14, 9, 0, 0, time.UTC)

func lateOrders() Facts {
	late := Band{Label: "not delivered when reviewed", Rate: num('c', "rate of not delivered when reviewed", 0.5982, UnitShare), Examples: 9315}
	early := Band{Label: "delivered in 1 to 4 days", Rate: num('d', "rate of delivered in 1 to 4 days", 0.0718, UnitShare), Examples: 6962}
	gain := num('e', "top-10% gain over the rule", 0.0279, UnitShare)
	return Facts{
		Source: Source{Kind: "goal", Family: "olist_orders_full", ID: "cut-bad-reviews"}, Title: "Fewer bad reviews",
		Outcome: "The order gets a 1 or 2 star review", Noun: "bad reviews spotted early",
		Base: num('a', "base rate", 0.1467, UnitShare), Examples: num('b', "examples", 98673, UnitCount),
		Bands: []Band{early, late}, BandsPin: strings.Repeat("f", 64), Decider: "rule", Model: "low-score-risk", Gain: &gain,
		Action: &Action{ID: "watch-late-orders", Title: "Watch open orders at risk of a bad review", Unit: "orders",
			Treated: num('1', "orders treated", 52, UnitCount), Chance: num('2', "chance", 0.5982, UnitShare), Band: &late},
		Risks: []string{"The simple rule decides, because the learned model did not meet the bar."},
	}
}

func build(t *testing.T, f Facts, conv *fakeConv) Memo {
	t.Helper()
	b := Builder{Pins: fakePins{}, Now: func() time.Time { return now }, Model: "m"}
	if conv != nil {
		b.Conv = conv
	}
	m, err := b.Build(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestBuildMakesSixPartsInOrder(t *testing.T) {
	m := build(t, lateOrders(), nil)
	keys := []string{}
	for _, p := range m.Parts {
		keys = append(keys, p.Key)
	}
	if strings.Join(keys, ",") != "problem,evidence,proposal,outcome,risks,ask" || m.Words != WordsCEAP || m.State != StateDraft {
		t.Fatalf("parts %v words %s", keys, m.Words)
	}
	if len(m.Parts[1].Charts) != 1 || !m.Parts[1].Charts[0].Bars[1].Highlight {
		t.Fatalf("evidence %+v", m.Parts[1])
	}
	filled := Fill(m.Parts[3].Text, m.Numbers)
	for _, want := range []string{"This count is likely too high", "If the rate holds: about 31 bad reviews spotted early in the 52 orders, range about 24 to 38.", "Cautious case, with the rate of the band", "not the effect of the action", "95% predictive interval"} {
		if !strings.Contains(filled, want) {
			t.Errorf("outcome %q lacks %q", filled, want)
		}
	}
	if !strings.Contains(strings.Join(m.Parts[4].Items, " "), "Small sample") || !strings.Contains(m.Parts[5].Text, "not the effect") {
		t.Errorf("risks %v ask %q", m.Parts[4].Items, m.Parts[5].Text)
	}
	all := ""
	for _, p := range m.Parts {
		all += p.Text + strings.Join(p.Items, " ")
	}
	for id := range known(m) {
		if !strings.Contains(all, Tag(id)) && id != strings.Repeat("e", 64) {
			t.Errorf("number %s is not placed in the text", id)
		}
	}
}

func known(m Memo) map[string]bool {
	out := map[string]bool{}
	for _, n := range m.Numbers {
		out[n.Pin] = true
	}
	return out
}

func TestPredictiveIntervalForFiftyTwoOrders(t *testing.T) {
	mid, low, high := Predict(52, Rate{K: 5570, N: 9315}, Draws, Seed)
	if int(mid+0.5) != 31 || low != 24 || high != 38 {
		t.Fatalf("got %.1f, %v to %v", mid, low, high)
	}
	_, wlow, whigh := Predict(52, Rate{Fixed: 0.598}, Draws, Seed)
	if whigh-wlow < 10 {
		t.Fatalf("a fixed chance still spreads by the binomial: %v to %v", wlow, whigh)
	}
	_, blow, bhigh := Predict(20000, Rate{K: 50, N: 100}, 2000, Seed)
	if blow > 9000 || bhigh < 11000 {
		t.Fatalf("large counts keep the rate uncertainty: %v to %v", blow, bhigh)
	}
	if _, l, _ := Predict(10, Rate{K: 0, N: 3}, 500, Seed); l != 0 {
		t.Fatalf("small shapes: %v", l)
	}
}

func TestReadoutReplacesTheRange(t *testing.T) {
	f := lateOrders()
	f.Readout = &Readout{Uplift: num('7', "uplift", 0.855, UnitShare), Low: num('8', "low", 0.79, UnitShare), High: num('9', "high", 0.92, UnitShare), From: "2026-11-17", To: "2026-12-15"}
	m := build(t, f, nil)
	text := Fill(m.Parts[3].Text, m.Numbers)
	if m.Interval.Kind != ReadoutKind || !strings.Contains(text, "Uplift 85.5% (95% interval 79.0% to 92.0%)") || strings.Contains(text, "range about") {
		t.Fatalf("outcome %q", text)
	}
}

func TestBlockedActionHasNoInterval(t *testing.T) {
	f := lateOrders()
	f.Action.Blocked = "no contact column."
	m := build(t, f, nil)
	if m.Interval != nil || !strings.Contains(m.Parts[2].Text, "blocked") {
		t.Fatalf("memo %+v", m.Parts[2])
	}
	f.Action = nil
	f.Decider = "model"
	m = build(t, f, nil)
	if !strings.Contains(m.Parts[2].Text, "No action uses") || !strings.Contains(m.Parts[5].Text, "Decide whether") {
		t.Fatalf("model memo %+v", m.Parts)
	}
}

func TestModelWordsAreKeptOnlyWhenSafe(t *testing.T) {
	m := build(t, lateOrders(), nil)
	base, examples := Tag(strings.Repeat("a", 64)), Tag(strings.Repeat("b", 64))
	cases := []struct {
		name, reply, want string
	}{
		{"placeholders only", `{"problem": "Bad reviews come in ` + base + ` of ` + examples + ` examples.", "summary": "Act on late orders."}`, WordsModel},
		{"label tokens", `{"problem": "{label:0}: ` + base + `.", "summary": "Act on {label:3}."}`, WordsModel},
		{"unknown label", `{"problem": "{label:9}: ` + base + `.", "summary": "Act."}`, WordsCEAP},
		{"a digit", `{"problem": "Bad reviews come in 14.7% of orders.", "summary": "Act."}`, WordsCEAP},
		{"unknown pin", `{"problem": "Bad reviews come in ` + Tag(strings.Repeat("0", 64)) + `.", "summary": "Act."}`, WordsCEAP},
		{"swapped auc", `{"problem": "The model scores 0.665 and the rule 0.721.", "summary": "Act."}`, WordsCEAP},
		{"no json", `I cannot`, WordsCEAP},
		{"empty", `{"problem": "", "summary": ""}`, WordsCEAP},
	}
	for _, c := range cases {
		conv := &fakeConv{reply: c.reply}
		got := build(t, lateOrders(), conv)
		if got.Words != c.want {
			t.Errorf("%s: words %s", c.name, got.Words)
		}
		if c.want == WordsCEAP && got.Parts[0].Text != m.Parts[0].Text {
			t.Errorf("%s: fallback text %q", c.name, got.Parts[0].Text)
		}
		if !strings.Contains(conv.asked, "Write no digits") || strings.Contains(conv.asked, "1 or 2 star") {
			t.Errorf("%s: prompt %q", c.name, conv.asked)
		}
	}
	if got := build(t, lateOrders(), &fakeConv{reply: `{"problem": "{label:0}: ` + base + `.", "summary": "Act on {label:3}."}`}); !strings.HasPrefix(got.Parts[0].Text, "The order gets a 1 or 2 star review: ") {
		t.Errorf("labels come back: %q", got.Parts[0].Text)
	}
	if got := build(t, lateOrders(), &fakeConv{err: errors.New("throttled")}); got.Words != WordsCEAP {
		t.Error("an error keeps CEAP's text")
	}
}

func TestFillAndDiff(t *testing.T) {
	n := num('a', "base rate", 0.1467, UnitShare)
	if Fill("rate "+Tag(n.Pin)+" and "+Tag(strings.Repeat("0", 64)), []Number{n}) != "rate 14.7% and ?" {
		t.Fatal("fill")
	}
	before := []Number{n, num('b', "examples", 98673, UnitCount)}
	after := []Number{num('c', "base rate", 0.15, UnitShare), num('d', "examples", 98673, UnitCount)}
	got := Diff(before, after)
	if len(got) != 1 || got[0].Before != "14.7%" || got[0].After != "15.0%" {
		t.Fatalf("diff %+v", got)
	}
	if FormatValue(-1234567, UnitCount) != "-1,234,567" {
		t.Fatal(FormatValue(-1234567, UnitCount))
	}
}

func TestPinErrorStopsTheMemo(t *testing.T) {
	b := Builder{Pins: fakePins{err: errors.New("boom")}, Now: func() time.Time { return now }}
	if _, err := b.Build(context.Background(), lateOrders()); err == nil {
		t.Fatal("want error")
	}
}

func TestCautiousCaseUsesTheNextHighestBandAndOneOutcomePin(t *testing.T) {
	f := lateOrders()
	slow := Band{Label: "delivered in 21 to 70 days", Rate: num('3', "rate of delivered in 21 to 70 days", 0.1583, UnitShare), Examples: 4200}
	f.Bands = append(f.Bands, slow)
	f.AsOf = "open as of 2018-10-17"
	m := build(t, f, nil)
	c := m.Interval.Cautious
	if c == nil || c.Band != slow.Label || int(c.Mid+0.5) != 8 || c.Low >= c.Mid || c.High <= c.Mid {
		t.Fatalf("cautious %+v", c)
	}
	filled := Fill(m.Parts[3].Text, m.Numbers)
	if !strings.HasPrefix(filled, "This count is likely too high") || !strings.Contains(filled, "52 orders open as of 2018-10-17") || !strings.Contains(filled, "about 8.2, range") {
		t.Fatalf("outcome %q", filled)
	}
	if m.Outcome == "" || !strings.Contains(Fill(m.Summary, m.Numbers), "about 8.2 in the cautious case") {
		t.Fatalf("outcome pin %q summary %q", m.Outcome, m.Summary)
	}
}

func TestSimulatedReadoutSaysSo(t *testing.T) {
	f := lateOrders()
	f.Readout = &Readout{Uplift: num('7', "uplift", 0.855, UnitShare), Low: num('8', "low", 0.79, UnitShare), High: num('9', "high", 0.92, UnitShare), From: "a", To: "b", Simulated: true}
	m := build(t, f, nil)
	if !strings.HasPrefix(m.Parts[3].Text, "Simulated answers") || !strings.HasPrefix(m.Interval.Text, "Simulated answers") {
		t.Fatalf("outcome %q", m.Parts[3].Text)
	}
}

func TestFormatValueRoundsLikeTheReport(t *testing.T) {
	for v, want := range map[float64]string{31.105: "31", 3.64: "3.6", 4: "4", 1234.4: "1,234"} {
		if got := FormatValue(v, UnitCount); got != want {
			t.Errorf("%v: %q, want %q", v, got, want)
		}
	}
}
