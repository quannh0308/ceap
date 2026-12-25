package plain

import (
	"regexp"
	"strings"
)

// Only words CEAP wrote reach the owner. A failure is CEAP's words when it carries a mark only CEAP's own code writes:
// the Go blocks' worded error (permanent:), the Python jobs' worded error (BlockError:), or a sentence of the run's own
// refusals. Any other text, whatever its shape, is raw and reads as an unexpected error of its step.
var (
	ownedMarks = []string{"permanent: ", "BlockError: ", "refused: "}
	// ownedLines are the refusals the runner wrote before it marked them; stored runs still hold them.
	ownedLines = regexp.MustCompile(`^(the chain check refused the run before any spend: |resumed as r-|recipe train candidates did not start: |` +
		`paused after \d+ failed runs|the recipe has no live version|a flow input names|recipe version \d+ cannot be read|` +
		`A step stopped on an error CEAP did not expect|The \w+ step stopped on an error CEAP did not expect|CEAP could not read )`)
	denied = regexp.MustCompile(`(?i)(access ?denied|not authorized to perform|status ?code:? ?403|\b403 forbidden|accessdeniedexception)`)
)

// Denied says whether a raw failure is an access denial, in any layer's words.
func Denied(s string) bool { return denied.MatchString(s) }

// Failure words the reason a run or block failed for the owner: CEAP's own words, with no ARN, account id, path,
// request id or store key; an access denial as the access sentence; anything else as an unexpected error.
func Failure(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	words, ok := Owned(s)
	switch {
	case ok && !Denied(words):
		words = blankName.ReplaceAllString(Scrub(words), "a $1 with no name")
		return Text(strings.ToUpper(words[:1]) + words[1:])
	case Denied(s):
		return DeniedWords("")
	}
	return UnexpectedWords("")
}

// Owned is the words of a failure CEAP itself wrote, its marks removed, and whether it is one.
func Owned(s string) (string, bool) {
	words := strings.TrimSpace(s)
	marked := false
	for again := true; again; {
		again = false
		for _, m := range ownedMarks {
			if rest, ok := strings.CutPrefix(words, m); ok {
				words, marked, again = strings.TrimSpace(rest), true, true
			}
		}
	}
	if words == "" {
		return "", false
	}
	return words, marked || ownedLines.MatchString(words)
}

// Worded is what the runner keeps of a failure: CEAP's own words, or the access sentence for the data named, or an
// unexpected error of the step. raw says the text was not CEAP's, so the caller logs it.
func Worded(s, step, data string) (words string, raw bool) {
	w, ok := Owned(s)
	switch {
	case ok && !Denied(w):
		return Scrub(strings.TrimSpace(s)), false
	case Denied(s):
		return DeniedWords(data), true
	}
	return UnexpectedWords(step), true
}

// DeniedWords is an access denial in words: which data could not be read, when known, and that it is an access
// problem of the stage, not a problem with the recipe. It never names a role, account, path or request.
func DeniedWords(what string) string {
	if what == "" {
		what = "the data this step reads"
	}
	return "CEAP could not read " + what + ": access to it was denied. This is an access problem on this stage, not a problem with the recipe; the stage owner can check the job's access, then run it again."
}

var stepVerbs = map[string]string{"data": "read the data", "features": "built the features", "target": "marked the target",
	"train": "trained the model", "judge": "judged the model", "accept": "made the model the champion", "score": "scored the units",
	"store": "stored the scores", "monitor": "watched the model", "filter": "dropped who may not be asked", "select": "picked the units",
	"arm": "held some back", "send": "sent the list", "measure": "measured the result", "setup": "set up the experiment",
	"trial": "ran a trial", "compare": "compared the trials", "promote": "promoted the winner"}

// UnexpectedWords is a raw error in words: the step that stopped, when known, and where the raw text is kept. The raw
// text itself is never shown.
func UnexpectedWords(step string) string {
	while := ""
	if v, ok := stepVerbs[step]; ok {
		while = " while it " + v
	}
	return "A step stopped on an error CEAP did not expect" + while + ", so the run failed. This is CEAP's problem, not a mistake in the recipe; the error text is kept in the run's logs for the stage owner."
}

var scrubs = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\{[^{}]*"(?:SdkResponseMetadata|ResultMetadata|TrainingJobStatus|FailureReason|errorMessage)"[\s\S]*\}`), "(details in the logs)"},
	{regexp.MustCompile(`arn:aws[a-z-]*:[^\s"',;)]+`), "an AWS resource"},
	{regexp.MustCompile(`(?i)\b(?:extended )?(?:request ?id|host ?id)\s*[:=]\s*[^,;)\s]+`), ""},
	{regexp.MustCompile(`\b\d{12}\b`), "this account"},
	{regexp.MustCompile(`(?:/tmp|/var|/home|/opt|/usr|/local|/mnt)/[^\s'",;)]+`), "a file"},
	{regexp.MustCompile(`\b[A-Z]{3,}#[^\s:;,]*`), ""},
	{regexp.MustCompile(`json: cannot unmarshal [^;]*`), "its reply could not be read"},
}

var (
	tidyColons = regexp.MustCompile(`:\s*:\s*`)
	tidyEnd    = regexp.MustCompile(`[,:]\s*(;|$)`)
)

// Scrub takes out of a line what only a log should hold: SDK response dumps, ARNs, account ids, request ids, file
// paths, store keys and decoder errors. The rest of the line stays as written.
func Scrub(s string) string {
	for _, r := range scrubs {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = tidyColons.ReplaceAllString(s, ": ")
	s = tidyEnd.ReplaceAllString(s, "$1")
	return strings.TrimSpace(s)
}
