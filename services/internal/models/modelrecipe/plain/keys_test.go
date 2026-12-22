package plain

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	judgeCall = regexp.MustCompile(`Judge(?:\.at_least|\.at_most)?\(\s*([A-Z_]+|"[a-z_]+")`)
	constant  = regexp.MustCompile(`(?m)^([A-Z_]+) = "([a-z_]+)"`)
	judgeDoc  = regexp.MustCompile(`"judge":\s*\{"name":\s*"([a-z_]+)"`)
)

// TestEveryJudgeMetricKeyHasWords reads the finder jobs' code for every metric key a judge writes, so a new judge metric
// with no words in keyWords fails the build before a page shows it raw.
// judgeKeysIn reads the metric keys one Python file's judges write.
func judgeKeysIn(src string) []string {
	consts := map[string]string{}
	for _, m := range constant.FindAllStringSubmatch(src, -1) {
		consts[m[1]] = m[2]
	}
	var found []string
	for _, m := range judgeCall.FindAllStringSubmatch(src, -1) {
		switch {
		case consts[m[1]] != "":
			found = append(found, consts[m[1]])
		case strings.HasPrefix(m[1], `"`):
			found = append(found, strings.Trim(m[1], `"`))
		}
	}
	for _, m := range judgeDoc.FindAllStringSubmatch(src, -1) {
		found = append(found, m[1])
	}
	return found
}

func TestEveryJudgeMetricKeyHasWords(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..", "..", "jobs", "src", "ceap_jobs")
	var found []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".py") {
			return err
		}
		raw, err := os.ReadFile(path)
		found = append(found, judgeKeysIn(string(raw))...)
		return err
	})
	if err != nil || len(found) < 4 {
		t.Fatalf("read the judges: %v, found %v", err, found)
	}
	for _, k := range found {
		if keyWords[k] == "" || !slices.Contains(JudgeKeys, k) {
			t.Errorf("judge metric %q has no words in keyWords and JudgeKeys", k)
		}
	}
	for _, k := range JudgeKeys {
		line := Text(k + " -0.04 against a bar of 0.10")
		if len(PageLeaks(line)) > 0 || regexp.MustCompile(`\b`+k+` -?\d`).MatchString(line) {
			t.Errorf("%s reads %q", k, line)
		}
	}
}

func TestRuleWordsAnyExpressionFromItsShape(t *testing.T) {
	cases := map[string]string{
		"invoice is not null":             "with an invoice",
		"customer_id is null":             "with no customer id",
		"churned = '1'":                   "where churned is 1",
		"churned = 0":                     "where churned is 0",
		"tip_amount >= 0.2 * fare_amount": "where tip amount is at least 0.2 times fare amount",
		"quantity < 0":                    "where quantity is less than 0",
		"status in ('a', 'b') AND x != 3": "where status is a or b and x is not 3",
	}
	for in, want := range cases {
		if got := Rule(in); got != want {
			t.Errorf("Rule(%q) = %q, want %q", in, got, want)
		}
		if l := PageLeaks("It keeps rows " + Rule(in) + "."); len(l) > 0 {
			t.Errorf("%q leaks %v", in, l)
		}
	}
	if !BlankName("permanent: the select block does not run the  rule yet") {
		t.Fatal("a blank rule name is not found")
	}
	if got := Failure("permanent: the select block does not run the  rule yet"); got != "The select block does not run a rule with no name yet" {
		t.Fatalf("%q", got)
	}
	if got := Failure("permanent: the select block names no rule"); got != "The select block names no rule" {
		t.Fatalf("%q", got)
	}
}

func TestUnitsNamesTheRecipesNoun(t *testing.T) {
	if got := Units("Stored 0 scored units; kept all 5,245 units.", "orders"); got != "Stored 0 scored orders; kept all 5,245 orders." {
		t.Fatalf("%q", got)
	}
}
