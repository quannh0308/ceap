package writeup

import (
	"regexp"
	"slices"
	"time"
)

// plainName is one AWS name and the owner's words for it.
type plainName struct {
	name  *regexp.Regexp
	words string
}

// plainNames say the AWS services a brief could name in the owner's words, the longest name first.
var plainNames = []plainName{
	{regexp.MustCompile(`\bS3 Tables, personal\b`), "kept apart"},
	{regexp.MustCompile(`\bS3 Tables\b`), "data tables"},
	{regexp.MustCompile(`\bS3 Vectors\b`), "search index"},
	{regexp.MustCompile(`\bStep Functions\b|\bstep_?functions\b|\bsfn\b`), "workflows"},
	{regexp.MustCompile(`\bEventBridge\b|\beventbridge\b`), "schedules"},
	{regexp.MustCompile(`\bDynamoDB\b|\bdynamodb\b`), "CEAP's records"},
	{regexp.MustCompile(`\bGlue\b|\bglue\b`), "data jobs"},
	{regexp.MustCompile(`\bBedrock\b|\bbedrock\b`), "AI model"},
	{regexp.MustCompile(`\bLambda\b|\blambda\b`), "the API"},
	{regexp.MustCompile(`\bAthena\b|\bathena\b`), "queries"},
	{regexp.MustCompile(`\bSageMaker\b|\bsagemaker\b`), "model training"},
	{regexp.MustCompile(`\bCloudWatch\b|\bcloudwatch\b`), "logs"},
	{regexp.MustCompile(`\bS3\b|\bs3\b`), "files"},
}

// awsOnly are the AWS names no customer data holds as a word, so a learnt line that names one is CEAP's own words.
var awsOnly = regexp.MustCompile(`\b(?:S3 Tables|S3 Vectors|Step Functions|EventBridge|DynamoDB|SageMaker|CloudWatch)\b`)

// isoTime is an ISO 8601 time in a text, such as 2026-12-21T12:53:13Z.
var isoTime = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:\d{2})`)

// testName is a test lane's or fixture's name at the start of a title, as "Lane T: card fraud".
var testName = regexp.MustCompile(`\b(?:Lane [A-Z][A-Za-z0-9]*|Fixture|S50[a-z0-9]*)\b`)

// dataStores are the plain stores of the built items the owner reads; any other store is a flow's step, which Runs
// already says.
var dataStores = []string{"data tables", "kept apart", "files", "search index", "CEAP's records"}

// PlainWords is the one wording layer CEAP's own brief texts pass (Built, Runs, Cost and their items): it says AWS
// names in the owner's words and ISO times as "21 Dec 12:53 UTC".
func PlainWords(text string) string {
	for _, p := range plainNames {
		text = p.name.ReplaceAllString(text, p.words)
	}
	return plainTimes(text)
}

// plainTimes says each ISO time of a text as "21 Dec 12:53 UTC"; the texts written from the data pass only this, so a
// product or a column named like a service keeps its name.
func plainTimes(text string) string {
	return isoTime.ReplaceAllStringFunc(text, func(s string) string {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return s
		}
		return t.UTC().Format(timeWords)
	})
}

// UnplainWords says why a text is not in the owner's words: it names an AWS service, holds an ISO time or names test
// work. strict is CEAP's own texts, which may name no service at all; a text from the data may name only the
// services no data names.
func UnplainWords(text string, strict bool) string {
	for _, p := range plainNames {
		if m := p.name.FindString(text); m != "" && strict {
			return "names " + m
		}
	}
	if m := awsOnly.FindString(text); m != "" {
		return "names " + m
	}
	if m := isoTime.FindString(text); m != "" {
		return "has the raw time " + m
	}
	if m := testName.FindString(text); m != "" {
		return "names the test work " + m
	}
	return ""
}

// plainBrief passes every text of a brief through PlainWords, leaves test work and the flows' steps out of Built and
// Runs, and drops the engineer names, so no AWS name, raw time or test lane reaches the owner.
func plainBrief(b *Brief) {
	b.Analysed.Text, b.Analysed.Fold, b.Analysed.Honesty = plainTimes(b.Analysed.Text), plainTimes(b.Analysed.Fold), plainTimes(b.Analysed.Honesty)
	for i := range b.Learnt {
		b.Learnt[i].Text, b.Learnt[i].ReadAs = plainTimes(b.Learnt[i].Text), plainTimes(b.Learnt[i].ReadAs)
	}
	for i := range b.Suggests {
		b.Suggests[i].Text = plainTimes(b.Suggests[i].Text)
	}
	b.Note = plainTimes(b.Note)
	plainBuilt(&b.Built)
	plainRuns(&b.Runs)
	b.Cost.Text, b.Cost.Fold = PlainWords(b.Cost.Text), PlainWords(b.Cost.Fold)
	for i, n := range b.Cost.NotCounted {
		b.Cost.NotCounted[i] = PlainWords(n)
	}
}

func plainBuilt(p *BuiltPart) {
	p.Text, p.Fold = PlainWords(p.Text), PlainWords(p.Fold)
	items := p.Items[:0]
	for _, it := range p.Items {
		it.Store, it.Purpose, it.Engineer = PlainWords(it.Store), PlainWords(it.Purpose), ""
		if slices.Contains(dataStores, it.Store) && !TestWork("", it.Purpose) {
			items = append(items, it)
		}
	}
	p.Items = items
}

func plainRuns(p *RunsPart) {
	p.Text, p.Fold = PlainWords(p.Text), PlainWords(p.Fold)
	items := p.Items[:0]
	for _, it := range p.Items {
		if TestWork("", it.Title) {
			continue
		}
		it.Trigger, it.Title, it.Services = PlainWords(it.Trigger), PlainWords(it.Title), []string{}
		items = append(items, it)
	}
	p.Items = items
}
