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
	// ownedLines are the sentences the runner wrote before it marked them (refusals, stops, expiry); stored runs still hold them.
	ownedLines = regexp.MustCompile(`^(the chain check refused the run before any spend: |resumed as r-|recipe train candidates did not start: |` +
		`paused after \d+ failed runs|the recipe has no live version|a flow input names|recipe version \d+ cannot be read|` +
		`A step stopped on an error CEAP did not expect|The \w+ step stopped on an error CEAP did not expect|CEAP could not read |` +
		`This run was stopped before it finished|This run passed the time limit of a recipe flow|This run's flow failed outside its blocks|` +
		`expired: no one approved in 7 days$)`)
	// earlierWords are CEAP's earlier sentences that now read in its current words.
	earlierWords = map[string]string{"expired: no one approved in 7 days": "No one approved this run in 7 days, so it expired."}
	denied       = regexp.MustCompile(`(?i)(access ?denied|not authorized to perform|status ?code:? ?403|\b403 forbidden|accessdeniedexception)`)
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
		words = Scrub(words)
		if !Known(words) {
			return UnexpectedWords("")
		}
		words = blankName.ReplaceAllString(words, "a $1 with no name")
		return Text(strings.ToUpper(words[:1]) + words[1:])
	case Denied(s) && knownKind(s) == "":
		return DeniedWords("")
	case knownKind(s) != "":
		k := knownKind(s)
		return strings.ToUpper(k[:1]) + k[1:] + "."
	}
	return UnexpectedWords("")
}

// knownKind is a raw failure CEAP knows by its kind (SageMaker could not assume a role, a quota, no capacity, a
// throttle), in words, or "" for any other.
func knownKind(s string) string {
	c := strings.ToLower(s)
	for _, k := range []string{"could not assume role", "resourcelimitexceeded", "account-level service limit", "insufficientcapacity", "capacityerror", "insufficient capacity", "throttl", "rate exceeded"} {
		if strings.Contains(c, k) {
			return sdkWords(s)
		}
	}
	return ""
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
	if w, ok := earlierWords[words]; ok {
		return w, true
	}
	return words, marked || ownedLines.MatchString(words)
}

// CauseWords is CEAP's plain cause, by kind, of an error whose text CEAP did not write: an access denial, a throttle,
// something not found, a quota, or an unexpected error. The text itself is never in it.
func CauseWords(s string) string {
	if Denied(s) {
		return "access was denied; the stage owner can check the job's access"
	}
	return sdkWords(s)
}

// markOf is the marks a line opens with, as written.
func markOf(s string) string {
	rest := strings.TrimSpace(s)
	for again := true; again; {
		again = false
		for _, m := range ownedMarks {
			if r, ok := strings.CutPrefix(rest, m); ok {
				rest, again = strings.TrimSpace(r), true
			}
		}
	}
	return strings.TrimSpace(s)[:len(strings.TrimSpace(s))-len(rest)]
}

// Worded is what the runner keeps of a failure: CEAP's own words, or the access sentence for the data named, or an
// unexpected error of the step. raw says the text was not CEAP's, so the caller logs it.
func Worded(s, step, data string) (words string, raw bool) {
	w, ok := Owned(s)
	switch {
	case ok && !Denied(w):
		return Guard(markOf(s)+Scrub(w), step)
	case knownKind(s) != "":
		return "permanent: " + knownKind(s) + ".", true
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

// scrubs are the forms only a log should hold. The first six (an SDK dump, ARNs, S3 URLs, request and host ids,
// account ids, absolute paths) run after allowOwn, which reads the kind of a wrapped error from its whole text; the
// rest (store keys, decoder text, stored file names) turn into words CEAP owns and run before it.
var scrubs = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\{[^{}]*"(?:SdkResponseMetadata|ResultMetadata|TrainingJobStatus|FailureReason|errorMessage)"[\s\S]*\}`), "(details in the logs)"},
	{regexp.MustCompile(`arn:aws[a-z-]*:[^\s"',;)]+`), "an AWS resource"},
	{regexp.MustCompile(`s3a?://[^\s"',;)]+`), "a file in the stage's bucket"},
	{regexp.MustCompile(`(?i)\b(?:extended )?(?:request ?id|host ?id)\s*[:=]\s*[^,;)\s]+`), ""},
	{regexp.MustCompile(`(^|[^\w-])\d{12}([^\w-]|$)`), "${1}this account${2}"},
	{regexp.MustCompile(`(?:/tmp|/var|/home|/opt|/usr|/local|/mnt)/[^\s'",;)]+`), "a file"},
	{regexp.MustCompile(`\bRECIPE#([a-z0-9-]+)/VERSION#0*(\d+)`), "recipe $1 version $2"},
	{regexp.MustCompile(`\bRECIPE#([a-z0-9-]+)/(?:BLOCK#([a-z]+)#0*(\d+))`), "version $3 of the $2 block of recipe $1"},
	{regexp.MustCompile(`\bRECIPE#([a-z0-9-]+)/RUN#\w+#(r-[\w-]+)`), "run $2 of recipe $1"},
	{regexp.MustCompile(`\bRECIPE#([a-z0-9-]+)\b[^\s:;,]*`), "recipe $1"},
	{regexp.MustCompile(`\b[A-Z]{3,}#[^\s:;,]*`), "a stored record"},
	{regexp.MustCompile(`\bjson: (?:cannot unmarshal|unknown field|invalid)[^;]*|invalid character '[^']*' [^;:]*|unexpected end of JSON input`), "it is not valid JSON"},
	{regexp.MustCompile(`(?:[\w.=-]+/)*(?:executions|athena|sagemaker|models|app-runs|tmp)/[^\s'",;):]+`), "a stored file"},
	{regexp.MustCompile(`\b[\w.=-]+(?:/[\w.=-]+)+\.(?:json|jsonl|parquet|csv|gz|zip|tar|py|txt|metadata)\b`), "a stored file"},
}

var (
	tidyColons = regexp.MustCompile(`:\s*:\s*`)
	tidyEnd    = regexp.MustCompile(`[,:]\s*(;|$)`)
)

// sdkText is where an SDK or runtime error starts inside a line: an exception or error class name, the Java and Go
// SDKs' service, status and error-code fields, a botocore "An error occurred (...)", a traceback or py4j.
var sdkText = regexp.MustCompile(`\(Service: |\b(?:Error|Status) Code:|\boperation error \w|\bhttps response error\b|\bapi error \w|` +
	`\bNoSuch[A-Z]\w*\b|\bAccessDenied\b|\b[A-Z][a-z]+(?:[A-Z][a-z]+)+(?:Exceeded|Fault|Denied|NotFound)\b|\b[A-Za-z]+Exception\b|\b[A-Z][A-Za-z0-9]*Error\b|\bAn error occurred \(|Traceback \(most recent|\bpy4j\.|\[Errno \d+\]`)

// sdkWords is a raw SDK or runtime clause in words, by its kind.
func sdkWords(clause string) string {
	c := strings.ToLower(clause)
	switch {
	case strings.Contains(c, "could not assume role"):
		return assumeWords(clause)
	case strings.Contains(c, "resourcelimitexceeded") || strings.Contains(c, "account-level service limit"):
		return "SageMaker has no room for this job in the account's quota; the stage owner can ask AWS for more"
	case strings.Contains(c, "insufficientcapacity") || strings.Contains(c, "capacityerror") || strings.Contains(c, "insufficient capacity"):
		return "SageMaker had no free instance of that type, so it can run again later"
	case strings.Contains(c, "throttl") || strings.Contains(c, "rate exceeded") || strings.Contains(c, "slow down"):
		return "AWS asked CEAP to slow down, so it can run again later"
	case Denied(clause):
		return "access was denied; the stage owner can check the job's access"
	case strings.Contains(c, "not found") || strings.Contains(c, "nosuch") || strings.Contains(c, "does not exist") || strings.Contains(c, "no such file"):
		return "something it needs was not found; the stage's logs have the details"
	}
	return "an error CEAP did not expect; the stage's logs have it"
}

var appRole = regexp.MustCompile(`role/(?:[\w+=,.@-]+/)*app/([a-z0-9][a-z0-9-]*?)(?:-[0-9a-f]{8,})?(?:[^\w-]|$)`)

// assumeTries is how a "Could not assume role" failure ran out: the first try and the six retries of the recipe train
// machine's SageMaker retry (SAGEMAKER_RETRY in infra/lib/recipe-states.ts), about five minutes in all.
const assumeTries = "after 7 tries over about 5 minutes"

// assumeWords is SageMaker's "Could not assume role" in words, naming the app whose install role it is when the
// role is an app's.
func assumeWords(clause string) string {
	role := "the job's role"
	if m := appRole.FindStringSubmatch(clause); m != nil {
		role = "the app's install role " + m[1]
	}
	return "SageMaker could not use " + role + " " + assumeTries + "; the stage owner can check that the role exists and trusts SageMaker"
}

// Scrub takes out of a line what only a log should hold: a clause of SDK or runtime error text (reworded by its kind),
// SDK response dumps, ARNs, account ids, request ids, file paths, store keys and decoder errors, and the marks CEAP's
// code writes. The rest of the line stays as written.
func Scrub(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	s = leadingTrim(stripMarks(s))
	for _, r := range scrubs[6:] {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = allowOwn(s)
	for _, r := range scrubs[1:6] {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = tidyColons.ReplaceAllString(s, ": ")
	s = tidyEnd.ReplaceAllString(s, "$1")
	return withSubject(strings.TrimSpace(s))
}

// stripMarks takes CEAP's marks off the front of a line, every time they repeat, before any other test.
func stripMarks(s string) string {
	s = strings.TrimSpace(s)
	for again := true; again; {
		again = false
		for _, m := range ownedMarks {
			if rest, ok := strings.CutPrefix(s, m); ok {
				s, again = strings.TrimSpace(rest), true
			}
		}
	}
	return s
}

// notOwn are the characters CEAP's own words never hold: they open data (a JSON object or list, a Go map or struct
// print, a pointer print) or a shell or path form.
var notOwn = regexp.MustCompile(`[{}\[\]&#$\\|~^]`)

// ownClause says whether one clause is CEAP's own words: none of the characters data opens with, no SDK or runtime
// error text, no JSON key.
func ownClause(c string) bool {
	c = placeholder.ReplaceAllString(c, "placeholder")
	return !notOwn.MatchString(c) && !sdkText.MatchString(c) && !jsonKey.MatchString(c) && !runtimeForm.MatchString(c)
}

// runtimeForm is text a runtime or a shell writes and CEAP never does: a pointer or hex address, a Go type print
// (errors.errorString), a process exit or signal, a panic or goroutine dump.
var runtimeForm = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b|\(\*[\w.]+\)|\b[a-z]\w*\.[a-z]\w*[A-Z]\w*\b|\bexit status -?\d+|\bCommand failed with exit code|\bsignal: \w+|\bpanic: |\bgoroutine \d+|\bcore dumped\b|\bKilled\b`)

// placeholder is a template name CEAP writes in its own words ({{dataset}}), not data.
var placeholder = regexp.MustCompile(`\{\{\w+\}\}`)

// splitOut splits s on sep only where no bracket, brace or parenthesis is open, so the inside of a wrapped error
// stays whole.
func splitOut(s, sep string) []string {
	var out []string
	depth, from := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth = max(depth-1, 0)
		}
		if depth == 0 && strings.HasPrefix(s[i:], sep) {
			out = append(out, s[from:i])
			from = i + len(sep)
			i += len(sep) - 1
		}
	}
	return append(out, s[from:])
}

// allowOwn keeps only the words CEAP wrote. A line is sentences ("; ") of clauses (": "), as CEAP wraps one error in
// another. In each sentence the clauses are kept up to the first that CEAP did not write; that clause and all after
// it, whatever their shape, become CEAP's plain cause by kind. A sentence that opens on text CEAP did not write reads
// as that cause when it is the first sentence and is dropped otherwise, and so are the sentences that only continue it
// (splitOut keeps what a bracket or parenthesis holds in one piece).
func allowOwn(s string) string {
	var out []string
	for i, sentence := range splitOut(s, "; ") {
		clauses := splitOut(sentence, ": ")
		kept := 0
		for kept < len(clauses) && ownClause(clauses[kept]) {
			kept++
		}
		if kept == len(clauses) {
			out = append(out, sentence)
			continue
		}
		words := sdkWords(strings.Join(clauses[kept:], ": "))
		switch {
		case kept > 0:
			out = append(out, strings.Join(clauses[:kept], ": ")+": "+words)
		case i == 0:
			out = append(out, words)
		}
	}
	return strings.Join(out, "; ")
}

var (
	leadingPunct = regexp.MustCompile(`^[^\p{L}\p{N}]+`)
	// quoted is a line that opens on a quoted value with its closing quote, as a field's reason names the value.
	quoted  = regexp.MustCompile(`^(?:"[^"]+"|'[^']+'|` + "`[^`]+`" + `)\s`)
	jsonKey = regexp.MustCompile(`"[\w -]+"\s*:`)
)

// withSubject keeps a plain subject on a scrubbed line: what the scrub left is never empty and never opens on
// punctuation, so a line whose subject was all raw text still says something whole.
// leadingTrim drops every non-word character at the start of a line, unless the line opens on a quoted value with its
// closing quote ("nosuchflow" is not one of the values ...).
func leadingTrim(s string) string {
	s = strings.TrimSpace(s)
	if quoted.MatchString(s) {
		return s
	}
	return strings.TrimSpace(leadingPunct.ReplaceAllString(s, ""))
}

func withSubject(s string) string {
	s = leadingTrim(s)
	if s == "" {
		return "the step could not finish; the stage's logs have the details"
	}
	return s
}
