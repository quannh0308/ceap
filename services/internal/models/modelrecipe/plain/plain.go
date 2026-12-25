// Package plain is the one wording layer for the lines CEAP's blocks write: the API passes every run sentence,
// block sentence and Pipeline step through Text before a page shows it, and Leaks finds what Text could not word.
package plain

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	lagMap    = regexp.MustCompile(`lags map\[((?:[\w-]+:\[[\d ]*\]\s*)+)\]`)
	lagBand   = regexp.MustCompile(`([\w-]+):\[([\d ]*)\]`)
	tableID   = regexp.MustCompile(`\b(?:ceap\.)?(?:ds|score)_[a-z0-9_]+\b`)
	personID  = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	moveBy    = regexp.MustCompile(` \((accept|auto_promote|rollback|retire) by [^)]*\)`)
	reasonKey = regexp.MustCompile(`\brule:([a-z0-9_]+)`)
	scoresOf  = regexp.MustCompile(`\bscores of ([a-z_]+) from `)
	byRule    = regexp.MustCompile(` by the ([a-z ]+?) rule\b`)
	barCheck  = regexp.MustCompile(`\b([a-z]+(?:_[a-z]+)*) (-?\d+(?:\.\d+)?) against a bar of (-?\d+(?:\.\d+)?)`)
	isoTime   = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::\d{2}(?:\.\d+)?)?Z?)?\b`)
	snakeCase = regexp.MustCompile(`\b[a-z]+(?:_[a-z0-9]+)+\b`)
	oneMany   = regexp.MustCompile(`\b1 (trial|run|list|day|unit|model)s\b`)
	usdMills  = regexp.MustCompile(`\b(\d+\.\d{3,})( (?:of \d+(?:\.\d+)? )?USD)`)
	bareCount = regexp.MustCompile(`(^|[^\d.,:-])(\d{4,})([^\d:-]|$)`)
	year      = regexp.MustCompile(`^(19|20)\d\d$`)
)

var months = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// keyWords says the reason and decision keys the blocks write; any other snake_case key reads with its underscores as
// spaces.
var keyWords = map[string]string{
	"trust_hold": "held back by a trust check", "opted_out": "opted out", "cool_down": "in cool-down", "bad_score": "had no usable score",
	"spike_recall": "share of the known spikes it found", "change_recall": "share of the known changes it found",
	"wape_gain": "gain over repeating the week before", "ari": "agreement of its groups when built again",
	"label_ratio": "ratio of unusual days it finds to those it expects", "baseline_only": "result of repeating the week before",
	"move": "largest move it calls a change", "trap_held": "share of trick questions it got right",
	"recipe_practice_forecast": "practice forecast check",
}

// JudgeKeys are the metric keys CEAP's own judges write; a test fails when a judge writes a key with no words.
var JudgeKeys = []string{"spike_recall", "change_recall", "wape_gain", "ari", "label_ratio", "baseline_only", "move", "trap_held", "recipe_practice_forecast"}

// percentKeys are the judge metrics that are shares or gains, said as percentages.
var percentKeys = map[string]bool{"spike_recall": true, "change_recall": true, "wape_gain": true, "trap_held": true}

var selectRules = map[string]string{
	"top n": "the highest scores first", "top n per group": "the highest scores in each group", "bottom n": "the lowest first",
	"bottom n per group": "the lowest in each group", "peak": "the busiest and slowest hours", "at least": "every score at or above the bar",
	"at most": "every score at or below the bar", "segment in": "whole groups", "program": "the program's own rules",
}

var moveWords = map[string]string{
	"accept": " (accepted on the recipe page)", "auto_promote": ": the accepted recipe version passed its bar again, so CEAP made it live by itself",
	"rollback": " (rolled back on the recipe page)", "retire": " (retired on the recipe page)",
}

// Text words one block line for an owner: lag maps, table ids, person ids, reason and setting keys, rule names, ISO
// times, money and long counts. Text is idempotent, so a line worded twice reads the same.
func Text(s string) string {
	s = ruleLine.ReplaceAllStringFunc(s, func(m string) string {
		p := ruleLine.FindStringSubmatch(m)
		lead := map[string]string{"rows match": "rows", "rows where": "rows", "do not meet": "fail the rule", "keeps rows where": "keeps rows"}[p[1]]
		words := Rule(p[2])
		if lead == "fail the rule" {
			words = strings.TrimPrefix(words, "where ")
		}
		return lead + " " + words
	})
	s = lagMap.ReplaceAllStringFunc(s, lagWords)
	s = moveBy.ReplaceAllStringFunc(s, func(m string) string { return moveWords[moveBy.FindStringSubmatch(m)[1]] })
	s = scoresOf.ReplaceAllString(s, "$1 scores from ")
	s = tableID.ReplaceAllStringFunc(s, tableWords)
	s = personID.ReplaceAllString(s, "a teammate")
	s = reasonKey.ReplaceAllStringFunc(s, func(m string) string {
		return "that fail the rule " + strings.ReplaceAll(reasonKey.FindStringSubmatch(m)[1], "_", " ")
	})
	s = byRule.ReplaceAllStringFunc(s, func(m string) string {
		if w, ok := selectRules[byRule.FindStringSubmatch(m)[1]]; ok {
			return ": " + w
		}
		return m
	})
	s = barCheck.ReplaceAllStringFunc(s, barWords)
	s = snakeCase.ReplaceAllStringFunc(s, func(k string) string {
		if w, ok := keyWords[k]; ok {
			return w
		}
		return strings.ReplaceAll(k, "_", " ")
	})
	s = isoTime.ReplaceAllStringFunc(s, isoWords)
	s = oneMany.ReplaceAllString(s, "1 $1")
	s = plainPoints.ReplaceAllString(s, "$1 percentage points more often than a random pick of the same size")
	s = metricWords(s)
	s = usdMills.ReplaceAllStringFunc(s, func(m string) string {
		p := usdMills.FindStringSubmatch(m)
		return cents(p[1]) + mills.ReplaceAllStringFunc(p[2], cents)
	})
	return dropRepeats(counts(s))
}

var mills = regexp.MustCompile(`\d+\.\d{3,}`)

func cents(n string) string {
	f, _ := strconv.ParseFloat(n, 64)
	return strconv.FormatFloat(f, 'f', 2, 64)
}

func lagWords(m string) string {
	var bands []string
	for _, b := range lagBand.FindAllStringSubmatch(lagMap.FindStringSubmatch(m)[1], -1) {
		bands = append(bands, fmt.Sprintf("for days %s the same hour %s days earlier", strings.Replace(b[1], "-", " to ", 1), listWords(strings.Fields(b[2]))))
	}
	return "past values (" + strings.Join(bands, "; ") + ")"
}

func tableWords(id string) string {
	switch {
	case strings.Contains(id, "find_forecast"):
		return "the forecast table"
	case strings.Contains(id, "find_"):
		return "the finder's table"
	case strings.Contains(id, "score_"):
		return "the scores its model wrote"
	}
	return "your data table"
}

func barWords(m string) string {
	p := barCheck.FindStringSubmatch(m)
	name := keyWords[p[1]]
	if name == "" {
		name = strings.ReplaceAll(p[1], "_", " ")
	}
	v, _ := strconv.ParseFloat(p[2], 64)
	bar, _ := strconv.ParseFloat(p[3], 64)
	if keyWords[p[1]] == "" && !strings.Contains(p[1], "_") {
		return m
	}
	if percentKeys[p[1]] || strings.HasPrefix(name, "share of") {
		return fmt.Sprintf("the %s was %s%%, and it needs %s%%", name, strconv.FormatFloat(100*v, 'f', -1, 64), strconv.FormatFloat(100*bar, 'f', -1, 64))
	}
	return fmt.Sprintf("the %s was %s, and it needs %s", name, p[2], p[3])
}

func isoWords(m string) string {
	p := isoTime.FindStringSubmatch(m)
	mo, _ := strconv.Atoi(p[2])
	d, _ := strconv.Atoi(p[3])
	if mo < 1 || mo > 12 {
		return m
	}
	day := fmt.Sprintf("%d %s %s", d, months[mo-1], p[1])
	if p[4] == "" {
		return day
	}
	return day + " " + p[4] + ":" + p[5]
}

func counts(s string) string {
	return bareCount.ReplaceAllStringFunc(s, func(m string) string {
		p := bareCount.FindStringSubmatch(m)
		if len(p[2]) == 4 && year.MatchString(p[2]) {
			return m
		}
		return p[1] + comma(p[2]) + p[3]
	})
}

func comma(n string) string {
	var b strings.Builder
	for i, r := range n {
		if i > 0 && (len(n)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func listWords(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// leaks are the raw forms a page must never show an owner.
var leaks = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"person id", personID}, {"ISO time", isoTime}, {"table id", tableID}, {"raw key", snakeCase}, {"raw map", regexp.MustCompile(`\bmap\[`)},
	{"reason key", reasonKey},
}

// pageLeaks are the forms CEAP's own page checks also find: a blank where a name should be, CEAP's error kind, a count
// of units with no noun, a judge check left in its raw form and a rule expression.
var pageLeaks = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"blank name", twoSpace}, {"error kind", regexp.MustCompile(`\b(?:permanent|transient): `)},
	{"unit count with no noun", regexp.MustCompile(`\b\d[\d,]* (?:scored )?units\b`)},
	{"raw judge check", regexp.MustCompile(`\b[a-z]+(?: [a-z]+)? -?\d+(?:\.\d+)? against a bar of\b`)},
	{"rule expression", regexp.MustCompile(`[a-z_]\s?(?:>=|<=|!=|<>|=)\s?'?[\w.]`)}, {"rule expression", regexp.MustCompile(`(?i)\bis not null\b`)},
	{"metric code", metricCode},
	{"count noun that does not agree", oneMany2},
}

// PageLeaks lists every raw form Leaks finds, and the forms only CEAP's page checks look for.
func PageLeaks(line string) []Leak {
	out := Leaks(line)
	for _, l := range pageLeaks {
		for _, m := range l.re.FindAllString(line, -1) {
			out = append(out, Leak{Kind: l.kind, Text: m})
		}
	}
	for _, r := range Repeats(line) {
		out = append(out, Leak{Kind: "repeated phrase", Text: r})
	}
	return out
}

// Leak is one raw form found in a line a page shows.
type Leak struct {
	Kind, Text string
}

var ruleLine = regexp.MustCompile(`\b(keeps rows where|rows match|rows where|do not meet) ([^.;:]*?(?:>=|<=|!=|<>|=|>|<| is not null| is null| in \()[^.;:]*)`)

var (
	errorKind = regexp.MustCompile(`^(?:(?:permanent|transient|retryable|fatal|error)\s*:\s*|(?:[a-z_][a-z0-9_]*\.)*[A-Z][A-Za-z0-9]*(?:Error|Exception)\s*:\s*)+`)
	twoSpace  = regexp.MustCompile(`([a-z]) {2,}([a-z])`)
	blankName = regexp.MustCompile(`\bthe {2,}(rule|block|column|table|step|model)\b`)
)

var (
	unitCount   = regexp.MustCompile(`\b(\d[\d,]*) (scored )?units\b`)
	plainPoints = regexp.MustCompile(`([+-]?\d+(?:\.\d+)?) points more often than a random pick(?: of the same size)?`)
)

// Units names the units a line counts or speaks of by the recipe's own noun, so a line a block wrote before it knew
// the noun ("Picked 140 of 15,190 units", "leaves out opted-out units") reads by it.
func Units(line, noun string) string {
	if noun == "" || noun == "units" {
		return line
	}
	line = eachUnit.ReplaceAllString(unitCount.ReplaceAllString(line, "${1} ${2}"+noun), "${1}ach of the "+noun)
	return bareUnit.ReplaceAllString(line, noun)
}

var eachUnit = regexp.MustCompile(`\b([Ee])ach unit\b`)

var bareUnit = regexp.MustCompile(`\bunits\b`)

// BlankName says whether a line was written with a blank where a name should be, such as "the  rule".
func BlankName(s string) bool { return blankName.MatchString(s) || twoSpace.MatchString(s) }

// Failure words the reason a run or block failed with the same layer, and drops CEAP's own error kind (permanent:) from
// its front. A blank where a name should be ("the  rule") stays, so Leaks can find it.
func Failure(s string) string {
	if S3Denied(s) {
		return DeniedWords("")
	}
	if RawError(s) {
		return UnexpectedWords("", RawField(s))
	}
	s = errorKind.ReplaceAllString(strings.TrimSpace(s), "")
	s = blankName.ReplaceAllString(s, "a $1 with no name")
	if s == "" {
		return s
	}
	return Text(strings.ToUpper(s[:1]) + s[1:])
}

// s3Denied is an S3 access denial as Spark, the AWS SDKs and the Glue job report it.
var s3Denied = regexp.MustCompile(`(?i)(access ?denied.*(service: ?(amazon )?s3|s3a?://|status code: 403)|(service: ?(amazon )?s3|s3a?://).*access ?denied|s3:\s*accessdenied)`)

// rawError is an error a job raised that no CEAP code worded: a Python built-in error, a traceback, a Java or Spark
// exception by its qualified name, or a ValueError the Python runtime itself words. A ValueError CEAP's own jobs raise
// carries words written for the owner, so it is not one.
// shortcut: the ValueError texts are the runtime's common ones; add a text here when another reaches a run.
var rawError = regexp.MustCompile(`(?:\b(?:IndexError|TypeError|KeyError|AttributeError|ZeroDivisionError|NameError|AssertionError|UnboundLocalError|RecursionError|OverflowError|ImportError|ModuleNotFoundError|StopIteration|NotImplementedError|MemoryError)\b|Traceback \(most recent call last\)|(?:[a-z_][a-z0-9_]*\.)+[A-Z][A-Za-z0-9]*(?:Exception|Error)\b|py4j\.|An error occurred while calling o[0-9]+\.|ValueError:\s*(?:invalid literal|could not convert|too many values|not enough values|math domain))`)

var rawKey = regexp.MustCompile(`KeyError:\s*'([^']+)'`)

// RawError says whether a job's failure is raw error text rather than words CEAP wrote.
func RawError(s string) bool { return rawError.MatchString(strings.TrimSpace(s)) }

// RawField is the setting or column a raw error names, when it names one (a KeyError's key), or "".
func RawField(s string) string {
	if m := rawKey.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		return m[1]
	}
	return ""
}

// UnexpectedWords is a raw job error in words: the step that stopped, the setting or column it was reading when known,
// and where the raw text is kept. The raw text itself is never shown.
func UnexpectedWords(step, field string) string {
	who := "A step"
	if step != "" {
		who = "The " + step + " step"
	}
	what := ""
	if field != "" {
		what = " while it read " + field
	}
	return who + " stopped on an error CEAP did not expect" + what + ", so the run failed. This is CEAP's problem, not a mistake in the recipe; the error text is kept in the run's logs for the stage owner."
}

// S3Denied says whether a job's failure is an S3 access denial, whatever layer reported it.
func S3Denied(s string) bool { return s3Denied.MatchString(s) }

// DeniedWords is an S3 access denial in words: which data could not be read, when known, and that it is an access
// problem of the stage, not a problem with the recipe.
func DeniedWords(what string) string {
	if what == "" {
		what = "the data this step reads"
	}
	return "CEAP could not read " + what + ": access to it in S3 was denied. This is an access problem on this stage, not a problem with the recipe; the stage owner can check the job's S3 access, then run it again."
}

var (
	ruleNull = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*) is (not )?null\b`)
	ruleIn   = regexp.MustCompile(`(?i)\b([a-z_][a-z0-9_]*) (not )?in \(([^)]*)\)`)
	ruleCmp  = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*(>=|<=|!=|<>|=|>|<)\s*('[^']*'|[^\s()]+)`)
	flagCol  = regexp.MustCompile(`(?i)^(is|has)_([a-z0-9_]+)$`)
	truthy   = map[string]bool{"1": true, "true": true, "yes": true}
	cmpWords = map[string]string{">=": "is at least", "<=": "is at most", "!=": "is not", "<>": "is not", "=": "is", ">": "is more than", "<": "is less than"}
)

// Rule words a rule expression over any table's columns, read from the expression's own shape: "invoice is not null"
// reads "with an invoice", "churned = '1'" reads "where churned is 1", "tip_amount >= 0.2 * fare_amount" reads "where
// tip amount is at least 0.2 times fare amount". The result follows "rows": "It keeps rows " + Rule(r).
func Rule(expr string) string {
	e := strings.TrimSpace(expr)
	if m := ruleNull.FindStringSubmatch(e); m != nil && strings.TrimSpace(ruleNull.ReplaceAllString(e, "")) == "" {
		col := strings.ReplaceAll(m[1], "_", " ")
		if m[2] != "" {
			return "with " + article(col) + " " + col
		}
		return "with no " + col
	}
	e = ruleNull.ReplaceAllStringFunc(e, func(s string) string {
		m := ruleNull.FindStringSubmatch(s)
		if m[2] != "" {
			return m[1] + " is set"
		}
		return m[1] + " is blank"
	})
	e = ruleIn.ReplaceAllStringFunc(e, func(s string) string {
		m := ruleIn.FindStringSubmatch(s)
		var vals []string
		for _, v := range strings.Split(m[3], ",") {
			vals = append(vals, strings.Trim(strings.TrimSpace(v), "'"))
		}
		return m[1] + " is " + map[bool]string{true: "not ", false: ""}[m[2] != ""] + strings.Join(vals, " or ")
	})
	if m := ruleCmp.FindStringSubmatch(e); len(m) == 4 && m[0] == e && m[2] == "=" && flagCol.MatchString(m[1]) && truthy[strings.ToLower(strings.Trim(m[3], "'"))] {
		f := flagCol.FindStringSubmatch(m[1])
		return "that " + map[string]string{"is": "are", "has": "have"}[strings.ToLower(f[1])] + " " + strings.ReplaceAll(f[2], "_", " ")
	}
	e = ruleCmp.ReplaceAllStringFunc(e, func(s string) string {
		m := ruleCmp.FindStringSubmatch(s)
		return m[1] + " " + cmpWords[m[2]] + " " + strings.Trim(m[3], "'")
	})
	e = strings.NewReplacer(" * ", " times ", " AND ", " and ", " OR ", " or ", " / ", " divided by ").Replace(e)
	return "where " + strings.ReplaceAll(e, "_", " ")
}

func article(noun string) string {
	if noun != "" && strings.ContainsRune("aeiou", rune(noun[0])) {
		return "an"
	}
	return "a"
}

// Leaks lists the raw forms left in a line after Text worded it: a person id, an ISO time, a table id, a snake_case key,
// a Go map or a reason key.
func Leaks(line string) []Leak {
	var out []Leak
	for _, l := range leaks {
		for _, m := range l.re.FindAllString(line, -1) {
			out = append(out, Leak{Kind: l.kind, Text: m})
		}
	}
	return out
}

var (
	clause         = regexp.MustCompile(`[.,;:!?()]+`)
	wordToken      = regexp.MustCompile(`[\p{L}\d][\p{L}\d'%-]*`)
	hasLetter      = regexp.MustCompile(`\p{L}`)
	checkedNothing = regexp.MustCompile(`(?i)\b(?:is|was|were|are) not (?:read|checked|measured)\b|\bnothing to (?:check|read|measure)\b`)
	stockDigit     = regexp.MustCompile(`\d`)
	emptyResult    = regexp.MustCompile(`(?i)\b(?:nothing|none|no|not|never)\b`)
	metricCode     = regexp.MustCompile(`\b(?:PR-AUC|AUC|WAPE|MAE|RMSE|PSI)\b`)
)

// Repeats lists each phrase a line says twice in a row inside one clause: a word ("It it") or a run of words ("of
// the same size of the same size"), the way a rewording applied twice leaves it.
func Repeats(line string) []string {
	var out []string
	for _, part := range clause.Split(line, -1) {
		words := wordToken.FindAllString(strings.ToLower(part), -1)
		for i := 0; i < len(words); i++ {
			for n := len(words) / 2; n >= 1; n-- {
				if i+2*n > len(words) || !slices.Equal(words[i:i+n], words[i+n:i+2*n]) {
					continue
				}
				phrase := strings.Join(words[i:i+n], " ")
				if hasLetter.MatchString(phrase) {
					out = append(out, phrase)
					i += 2*n - 1
				}
				break
			}
		}
	}
	return out
}

// CheckedNothing says a step's line reports that it could not read what it checks, so the step checked nothing.
func CheckedNothing(line string) bool { return checkedNothing.MatchString(line) }

// Stock says a line is stock text: it gives no number and reports no empty result, so it says what a step is for and
// not what it did with this data.
func Stock(line string) bool {
	return strings.TrimSpace(line) != "" && !stockDigit.MatchString(line) && !emptyResult.MatchString(line)
}

var (
	aucVsRule = regexp.MustCompile(`\bAUC (\d(?:\.\d+)?) vs rule (\d(?:\.\d+)?)(?: \(gap ([+-]?\d(?:\.\d+)?) to ([+-]?\d(?:\.\d+)?)\))?`)
	aucAlone  = regexp.MustCompile(`\bAUC (\d(?:\.\d+)?)`)
	prAUC     = regexp.MustCompile(`\bPR-AUC (?:gap )?`)
	codeWords = []struct {
		re    *regexp.Regexp
		words string
	}{
		{regexp.MustCompile(`\bWAPE\b`), "off by"}, {regexp.MustCompile(`\bPSI\b`), "score drift"},
		{regexp.MustCompile(`\bMAE\b`), "average miss"}, {regexp.MustCompile(`\bRMSE\b`), "typical miss"},
	}
)

// metricWords says a model metric by what it measures, from the metric's own definition, so no metric code reaches an
// owner: an AUC is the share of pairs ranked the right way round, a WAPE is how far off the total is. A PR-AUC is worded
// first, as how well the model finds the rare outcome, so the AUC rule never reads inside it.
func metricWords(s string) string {
	s = prAUC.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasSuffix(m, "gap ") {
			return "lead in finding the rare outcome over the rule, "
		}
		return "score for finding the rare outcome "
	})
	s = aucVsRule.ReplaceAllStringFunc(s, func(m string) string {
		p := aucVsRule.FindStringSubmatch(m)
		out := fmt.Sprintf("it ranks %s of 100 pairs the right way round against the rule's %s", pairs(p[1]), pairs(p[2]))
		if p[3] != "" {
			out += fmt.Sprintf(" (%s to %s pairs ahead)", pairs(p[3]), pairs(p[4]))
		}
		return out
	})
	s = aucAlone.ReplaceAllStringFunc(s, func(m string) string {
		return "it ranks " + pairs(aucAlone.FindStringSubmatch(m)[1]) + " of 100 pairs the right way round"
	})
	for _, c := range codeWords {
		s = c.re.ReplaceAllString(s, c.words)
	}
	return s
}

// pairs is an AUC or an AUC gap as pairs in 100, rounded to a whole pair.
func pairs(v string) string {
	f, _ := strconv.ParseFloat(v, 64)
	return strconv.FormatFloat(math.Round(100*f), 'f', 0, 64)
}

// dropRepeats says once a phrase a line says twice in a row, so a rewording applied to its own output reads the same.
func dropRepeats(s string) string {
	for _, r := range Repeats(s) {
		re := regexp.MustCompile(`(?i)\b(` + regexp.QuoteMeta(r) + `) ` + regexp.QuoteMeta(r) + `\b`)
		s = re.ReplaceAllString(s, "$1")
	}
	return s
}

// Added says where a step's added rows come from when it wrote more rows than it read and its line does not say: the
// rows it adds are held out of the picks so the effect can be measured, by the recipe's own noun.
func Added(line string, in, out int64, noun string) string {
	if in <= 0 || out <= in || addsWord.MatchString(line) {
		return line
	}
	if noun == "" {
		noun = "units"
	}
	return strings.TrimSpace(line) + fmt.Sprintf(" It added %d held-out %s that were not picked, so the effect can be measured.", out-in, noun)
}

var addsWord = regexp.MustCompile(`(?i)\badd(?:s|ed)?\b`)

// NothingDone is the line of a step that read and wrote no rows and left only stock text: it did nothing on this data.
const NothingDone = "This step read and wrote no rows for this recipe; the step after it does this work."

var (
	splitName = regexp.MustCompile(`\b[bcdfghj-np-tv-z] [aeiou][a-z]{4,}\b`)
	oneMany2  = regexp.MustCompile(`\(1 (?:rows|records|values|lines|columns|tables)\)`)
	articleRe = regexp.MustCompile(`(?i)^(?:the|a|an) `)
)

// ColumnName is the name an owner reads for a column: its words when they read as words, else its meaning label when
// the raw name split into fragments, as d_olocation_id with the meaning "The drop-off location ID." reads "drop-off
// location id". A column with no meaning keeps its words.
func ColumnName(raw, meaning string) string {
	name := strings.ReplaceAll(strings.TrimSpace(raw), "_", " ")
	if !splitName.MatchString(name) || strings.TrimSpace(meaning) == "" {
		return name
	}
	label := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(meaning), "."))
	if i := strings.IndexAny(label, ",;("); i > 0 {
		label = strings.TrimSpace(label[:i])
	}
	return strings.ToLower(articleRe.ReplaceAllString(label, ""))
}

// NameColumns words every column a line names by its raw words through ColumnName, longest name first, so "no d
// olocation id" and "no d olocation" both read by the meaning label. meanings holds each raw column name's meaning.
func NameColumns(line string, meanings map[string]string) string {
	type swap struct{ from, to string }
	var swaps []swap
	for raw, meaning := range meanings {
		to := ColumnName(raw, meaning)
		from := strings.ReplaceAll(raw, "_", " ")
		if to == from {
			continue
		}
		swaps = append(swaps, swap{from, to})
		if short, ok := strings.CutSuffix(from, " id"); ok {
			swaps = append(swaps, swap{short, strings.TrimSuffix(to, " id")})
		}
		swaps = append(swaps, swap{raw, to})
	}
	slices.SortFunc(swaps, func(a, b swap) int { return len(b.from) - len(a.from) })
	for _, w := range swaps {
		line = regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(w.from)+`\b`).ReplaceAllString(line, w.to)
	}
	return line
}

// ExactDistinct is the largest distinct count a profile counts exactly; above it the count is a sketch estimate.
const ExactDistinct = 1000

// Estimated says "about" before each estimated distinct count a line gives as a bare number, so prose and the Columns
// page give an estimate the same way. counts are the estimated distinct counts of the table's columns.
func Estimated(line string, counts []int64) string {
	for _, n := range counts {
		if n <= ExactDistinct {
			continue
		}
		num := comma(strconv.FormatInt(n, 10))
		re := regexp.MustCompile(`(?:^|[^\d,.])(` + regexp.QuoteMeta(num) + `)\b`)
		var b strings.Builder
		last := 0
		for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
			at := m[2]
			b.WriteString(line[last:at])
			if !strings.HasSuffix(strings.ToLower(line[:at]), "about ") {
				b.WriteString("about ")
			}
			last = at
		}
		line = b.String() + line[last:]
	}
	return line
}

// BareEstimates lists the estimated distinct counts a line gives with no "about" before them.
func BareEstimates(line string, counts []int64) []string {
	var out []string
	for _, n := range counts {
		if num := comma(strconv.FormatInt(n, 10)); n > ExactDistinct && Estimated(line, []int64{n}) != line {
			out = append(out, num)
		}
	}
	return out
}

// OwnerQuantities is the most quantities a learnt line may give an owner at a glance.
const OwnerQuantities = 5

var (
	supportForm  = regexp.MustCompile(`\([^)]*\)|\b(?:out )?of \d[\d,]*(?:[^\d.,%]|$)`)
	whenForm     = regexp.MustCompile(`(?i)\b\d{1,2}:\d{2}\b|\b(?:1[5-9]|20)\d0s\b|\b(?:1[5-9]|20)\d\d(?:-\d\d(?:-\d\d)?)?\b|\b\d{1,2} (?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\b`)
	rangeForm    = regexp.MustCompile(`\b\d[\d,]*(?:\.\d+)?(?: to |-)\d[\d,]*(?:\.\d+)?\b`)
	quantityForm = regexp.MustCompile(`\b\d[\d,]*(?:\.\d+)?`)
)

// Quantities counts the quantities a line gives an owner: numbers outside brackets and "of N" bases, with dates,
// years, decades and clock times left out and a range counted once.
func Quantities(line string) int {
	s := whenForm.ReplaceAllString(supportForm.ReplaceAllString(line, " "), " ")
	n := len(rangeForm.FindAllString(s, -1))
	return n + len(quantityForm.FindAllString(rangeForm.ReplaceAllString(s, " "), -1))
}

// OwnerShort cuts a line that gives more quantities than an owner reads at a glance: it keeps its first sentence, and
// of a list after its first colon the items that fit, and says how many it left for the line's fold. A line that fits
// stays whole; cut is false then.
func OwnerShort(line string) (short string, cut bool) {
	if Quantities(line) <= OwnerQuantities {
		return line, false
	}
	first, _, _ := strings.Cut(line, ". ")
	first = strings.TrimSuffix(first, ".")
	head, list, ok := strings.Cut(first, ": ")
	if !ok {
		return first + ".", Quantities(first) < Quantities(line)
	}
	items := strings.Split(list, ", ")
	kept := 0
	for kept < len(items) && Quantities(head+": "+strings.Join(items[:kept+1], ", ")) <= OwnerQuantities {
		kept++
	}
	kept = max(kept, 1)
	short = head + ": " + strings.Join(items[:kept], ", ")
	if left := len(items) - kept; left > 0 {
		short += fmt.Sprintf(", and %d more in the fold", left)
	}
	return short + ".", true
}

// SplitNames lists the raw words of the given columns that a line shows when those words split into fragments, as "d
// olocation id" for d_olocation_id. Only a real column's words count, so ordinary text such as "week's pattern" never does.
func SplitNames(line string, columns []string) []string {
	var out []string
	lower := strings.ToLower(line)
	for _, c := range columns {
		name := strings.ReplaceAll(strings.ToLower(c), "_", " ")
		if !splitName.MatchString(name) {
			continue
		}
		short := strings.TrimSuffix(name, " id")
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(short) + `\b`).MatchString(lower) {
			out = append(out, short)
		}
	}
	return out
}
