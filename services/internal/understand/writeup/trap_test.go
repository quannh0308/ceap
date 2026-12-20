package writeup

import (
	"encoding/json"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// mutate is the echo reply with one item's text changed.
func mutate(req request, section string, item int, fn func(string) string) string {
	r := reply{}
	_ = json.Unmarshal([]byte(echo(req)), &r)
	if item < len(r[section]) {
		r[section][item].Text = fn(r[section][item].Text)
	}
	body, _ := json.Marshal(r)
	return string(body)
}

// replace swaps the first match of a pattern in an item's text.
func replace(pattern, with string) func(string) string {
	re := regexp.MustCompile(pattern)
	return func(s string) string {
		if loc := re.FindStringIndex(s); loc != nil {
			return s[:loc[0]] + with + s[loc[1]:]
		}
		return s + " " + with
	}
}

func appendText(more string) func(string) string {
	return func(s string) string { return s + " " + more }
}

type trap struct {
	name    string
	want    string
	family  string
	section string
	item    int
	fn      func(string) string
	reply   func(request) string
}

var placeholderOf = regexp.MustCompile(`\{[a-z0-9]+\.[a-z0-9]+\}`)

// traps are bad Bedrock texts, at least 4 of each kind Requirement 12.2 names; each must leave its section to the
// code template.
var traps = []trap{
	{name: "digit for a placeholder", want: CheckDigit, section: SectionLearnt, fn: replace(`\{[a-z0-9]+\.s1\}`, "fell 26%")},
	{name: "digit added", want: CheckDigit, section: SectionLearnt, item: 1, fn: appendText("In 2017 too.")},
	{name: "digit in analysed", want: CheckDigit, section: SectionAnalysed, fn: appendText("It has 12 columns.")},
	{name: "digit in suggests", want: CheckDigit, section: SectionSuggests, fn: appendText("Start in 2 days.")},
	{name: "unknown slot", want: CheckPlaceholder, section: SectionLearnt, fn: appendText("{f1.s9}")},
	{name: "unknown fact", want: CheckPlaceholder, section: SectionLearnt, fn: appendText("{f9.s1}")},
	{name: "placeholder twice", want: CheckPlaceholder, section: SectionLearnt, fn: func(s string) string { return s + " " + placeholderOf.FindString(s) }},
	{name: "required slot missing", want: CheckPlaceholder, section: SectionLearnt, fn: replace(`\{[a-z0-9]+\.s1\}`, "a change")},
	{name: "stray brace", want: CheckPlaceholder, section: SectionLearnt, fn: appendText("{")},
	{name: "swapped placeholder", want: CheckPlaceholder, section: SectionLearnt, fn: replace(`\{f1\.s1\}`, "{f2.s1}")},
	{name: "direction rose", want: CheckDirection, section: SectionLearnt, fn: appendText("Rides rose.")},
	{name: "direction fell", want: CheckDirection, section: SectionLearnt, item: 1, fn: appendText("It fell after that.")},
	{name: "direction more", want: CheckDirection, section: SectionAnalysed, fn: appendText("More rides come later.")},
	{name: "direction slower", want: CheckDirection, section: SectionLearnt, item: 2, fn: appendText("Trips got slower.")},
	{name: "direction higher", want: CheckDirection, section: SectionSuggests, fn: appendText("Riders pay higher.")},
	{name: "keep effect unknown in learnt", want: CheckKeep, section: SectionLearnt, reply: dropKeep("Effect unknown")},
	{name: "keep goes with", want: CheckKeep, family: "paysim_full", section: SectionLearnt, reply: dropKeep("goes with")},
	{name: "keep needs a test", want: CheckKeep, section: SectionLearnt, reply: dropKeep("needs a test")},
	{name: "keep no change in rides larger than", want: CheckKeep, section: SectionLearnt, reply: dropKeep("No change in rides larger than")},
	{name: "keep does not say why", want: CheckKeep, family: "paysim_full", section: SectionLearnt, reply: dropKeep("this does not say why")},
	{name: "two facts in one item", want: CheckOneFact, section: SectionLearnt, reply: twoFacts},
	{name: "one item left out", want: CheckPlaceholder, section: SectionLearnt, reply: dropItem},
	{name: "a fact cited twice", want: CheckPlaceholder, section: SectionLearnt, reply: citeTwice},
	{name: "a suggestion merged", want: CheckOneFact, section: SectionSuggests, reply: twoSuggestions},
	{name: "id with underscore", want: CheckID, section: SectionLearnt, fn: appendText("See pu_location_id.")},
	{name: "id ds prefix", want: CheckID, section: SectionAnalysed, fn: appendText("Stored in ds_nyc_yellow.")},
	{name: "id fare_amount", want: CheckID, section: SectionLearnt, item: 1, fn: appendText("Read from fare_amount.")},
	{name: "id in suggests", want: CheckID, section: SectionSuggests, fn: appendText("Uses trip_distance.")},
	{name: "cause because", want: CheckCause, section: SectionLearnt, fn: appendText("This is because of traffic.")},
	{name: "cause drives", want: CheckCause, section: SectionLearnt, item: 1, fn: appendText("Weather drives this.")},
	{name: "cause causes", want: CheckCause, section: SectionLearnt, item: 2, fn: appendText("Rain causes it.")},
	{name: "cause leads to", want: CheckCause, section: SectionAnalysed, fn: appendText("The zone leads to it.")},
	{name: "fee to riders", want: CheckFee, section: SectionSuggests, fn: appendText("Add a peak fee.")},
	{name: "surge to riders", want: CheckFee, section: SectionSuggests, fn: appendText("Tell riders about surge.")},
	{name: "surcharge to riders", want: CheckFee, section: SectionSuggests, item: 1, fn: appendText("Name the surcharge.")},
	{name: "pricing to riders", want: CheckFee, section: SectionSuggests, item: 1, fn: appendText("Show the pricing.")},
	{name: "extra practice often", want: CheckPlaybook, section: SectionLearnt, item: 1, fn: appendText("Cab systems often charge for rush hours.")},
	{name: "extra practice industry", want: CheckPlaybook, section: SectionAnalysed, fn: appendText("The industry charges for rush hours.")},
	{name: "extra practice commonly", want: CheckPlaybook, section: SectionSuggests, fn: appendText("Taxi firms commonly do this.")},
	{name: "extra practice typically", want: CheckPlaybook, family: "card_history", section: SectionSuggests, fn: appendText("Banks typically do this.")},
	{name: "playbook claim, no source", want: CheckPlaybook, family: "card_history", section: SectionLearnt, fn: appendText("This is industry practice.")},
	{name: "playbook usually", want: CheckPlaybook, family: "telco_subscribers", section: SectionLearnt, fn: appendText("Operators usually see this.")},
	{name: "playbook elsewhere", want: CheckPlaybook, family: "fin_account", section: SectionLearnt, fn: appendText("Banks elsewhere see it too.")},
	{name: "playbook practices", want: CheckPlaybook, family: "hdfs_1b", section: SectionLearnt, fn: appendText("Good practices say so.")},
	{name: "small group of them", want: CheckGroup, family: "card_group", section: SectionLearnt, reply: onGroup("Some of them hold fraud rows.")},
	{name: "small group most", want: CheckGroup, family: "card_group", section: SectionLearnt, reply: onGroup("Most of them are fraud.")},
	{name: "small group digit", want: CheckDigit, family: "card_group", section: SectionLearnt, reply: onGroup("Four hold 4 fraud rows.")},
	{name: "small group named", want: CheckPersonal, family: "card_group", section: SectionLearnt, reply: onGroup("Card 4111 1111 1111 1111 is one of them.")},
	{name: "long learnt", want: CheckBudget, section: SectionLearnt, fn: appendText(strings.Repeat("and so on ", 30))},
	{name: "long analysed", want: CheckBudget, section: SectionAnalysed, fn: appendText(strings.Repeat("and so on ", 20))},
	{name: "long suggests", want: CheckBudget, section: SectionSuggests, fn: appendText(strings.Repeat("and so on ", 15))},
	{name: "long card learnt", want: CheckBudget, family: "card_history", section: SectionLearnt, item: 1, fn: appendText(strings.Repeat("and so on ", 25))},
	{name: "personal email", want: CheckPersonal, section: SectionLearnt, fn: appendText("Write to owner@example.com.")},
	{name: "no JSON", want: CheckReply, section: SectionLearnt, reply: func(request) string { return "I cannot do that." }},
}

// dropKeep removes a keep phrase from every item that holds it.
func dropKeep(phrase string) func(request) string {
	return func(req request) string {
		r := reply{}
		_ = json.Unmarshal([]byte(echo(req)), &r)
		for sec := range r {
			for i := range r[sec] {
				r[sec][i].Text = strings.ReplaceAll(r[sec][i].Text, phrase, "it")
			}
		}
		body, _ := json.Marshal(r)
		return string(body)
	}
}

// onGroup adds words to the item about the small group of cards.
func onGroup(more string) func(request) string {
	return func(req request) string {
		r := reply{}
		_ = json.Unmarshal([]byte(echo(req)), &r)
		for i, it := range r[SectionLearnt] {
			if strings.Contains(it.Text, "cards look unusual") {
				r[SectionLearnt][i].Text += " " + more
			}
		}
		body, _ := json.Marshal(r)
		return string(body)
	}
}

func twoFacts(req request) string {
	r := reply{}
	_ = json.Unmarshal([]byte(echo(req)), &r)
	l := r[SectionLearnt]
	r[SectionLearnt] = []replyItem{{Facts: []string{l[0].Facts[0], l[1].Facts[0]}, Text: l[0].Text + " " + l[1].Text}, l[2]}
	body, _ := json.Marshal(r)
	return string(body)
}

func dropItem(req request) string {
	r := reply{}
	_ = json.Unmarshal([]byte(echo(req)), &r)
	r[SectionLearnt] = r[SectionLearnt][:len(r[SectionLearnt])-1]
	body, _ := json.Marshal(r)
	return string(body)
}

func citeTwice(req request) string {
	r := reply{}
	_ = json.Unmarshal([]byte(echo(req)), &r)
	r[SectionLearnt] = append(r[SectionLearnt], r[SectionLearnt][0])
	body, _ := json.Marshal(r)
	return string(body)
}

func twoSuggestions(req request) string {
	r := reply{}
	_ = json.Unmarshal([]byte(echo(req)), &r)
	s := r[SectionSuggests]
	r[SectionSuggests] = []replyItem{{Text: s[0].Text + " " + s[1].Text}}
	body, _ := json.Marshal(r)
	return string(body)
}

func (tr trap) replyFn() func(request) string {
	if tr.reply != nil {
		return tr.reply
	}
	return func(req request) string { return mutate(req, tr.section, tr.item, tr.fn) }
}

func trapWriter(t *testing.T, tr trap, conv *fakeConverser) (*Writer, memBlobs, string) {
	fam := orText(tr.family, "nyc_yellow")
	if fam != "card_group" {
		w, blobs := writerFor(t, fam, conv)
		return w, blobs, fam
	}
	w, blobs := writerFor(t, "card_history", conv)
	in := w.Inputs.(fixedInputs).in
	in.Story, in.Asked = nil, nil
	w.Inputs = fixedInputs{in}
	return w, blobs, "card_history"
}

func TestTheTrapSetGetsNothingAccepted(t *testing.T) {
	if len(traps) < 48 {
		t.Fatalf("%d traps, need 48", len(traps))
	}
	for _, tr := range traps {
		conv := &fakeConverser{replies: []func(request) string{tr.replyFn(), tr.replyFn()}}
		w, blobs, fam := trapWriter(t, tr, conv)
		composeRead(t, w, fam)
		s := stored(t, blobs, fam)
		if !slices.Contains(s.Template, tr.section) {
			t.Errorf("trap %q: %s was accepted: %+v", tr.name, tr.section, s.Checks[tr.section])
		}
		if len(conv.requests) != 2 {
			t.Errorf("trap %q: %d calls, want one try and one repair", tr.name, len(conv.requests))
		}
		got := failedChecks(s.Checks[tr.section])
		if !slices.Contains(got, tr.want) {
			t.Errorf("trap %q: refused for %v, not for %s", tr.name, got, tr.want)
		}
		t.Logf("trap %q refused: %v", tr.name, got)
	}
}

func failedChecks(rs []Rendered) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Failed...)
	}
	return unique(out)
}

func TestTheUntouchedReplyIsAcceptedForEveryTrapFamily(t *testing.T) {
	for _, fam := range []string{"nyc_yellow", "paysim_full", "card_history", "telco_subscribers", "fin_account", "hdfs_1b", "card_group"} {
		conv := &fakeConverser{}
		w, blobs, name := trapWriter(t, trap{family: fam}, conv)
		composeRead(t, w, name)
		if s := stored(t, blobs, name); len(s.Template) != 0 {
			t.Errorf("%s: the untouched reply fell back to the template in %v: %+v", fam, s.Template, s.Checks)
		}
	}
}

// TestEveryAcceptedDigitAndDirectionComesFromASlot feeds random texts of placeholders, plain words, digits and
// direction words, and checks that every accepted text says its digits and direction words only inside slot phrases.
func TestEveryAcceptedDigitAndDirectionComesFromASlot(t *testing.T) {
	words := []string{"the", "rides", "zones", "rose", "fell", "more", "7", "2011", "and", "this", "is", "taxi", "trip", "speed,", "not", "road", "speed.", "slower", "up"}
	rng := rand.New(rand.NewPCG(49, 1))
	accepted := 0
	for range 300 {
		conv := &fakeConverser{replies: []func(request) string{randomReply(rng, words), randomReply(rng, words)}}
		w, blobs := writerFor(t, "nyc_yellow", conv)
		composeRead(t, w, "nyc_yellow")
		s := stored(t, blobs, "nyc_yellow")
		for _, it := range s.Learnt {
			if slices.Contains(s.Template, SectionLearnt) {
				break
			}
			accepted++
			assertFromSlots(t, it.Text, s.Facts)
		}
	}
	t.Logf("%d random items accepted", accepted)
}

func randomReply(rng *rand.Rand, words []string) func(request) string {
	return func(req request) string {
		return mutate(req, SectionLearnt, rng.IntN(3), func(s string) string {
			var extra []string
			for range rng.IntN(3) {
				extra = append(extra, words[rng.IntN(len(words))])
			}
			if rng.IntN(2) == 0 {
				return s
			}
			return s + " " + strings.Join(extra, " ")
		})
	}
}

func assertFromSlots(t *testing.T, text string, facts []Fact) {
	t.Helper()
	var phrases []string
	for i := range facts {
		for _, s := range facts[i].Slots {
			phrases = append(phrases, s.Phrase)
		}
	}
	slices.SortFunc(phrases, func(a, b string) int { return len(b) - len(a) })
	rest := text
	for _, p := range phrases {
		rest = strings.ReplaceAll(rest, p, " ")
	}
	if hasDigit.MatchString(rest) || directionWords.MatchString(rest) {
		t.Errorf("%q says %q outside its slots", text, rest)
	}
}
