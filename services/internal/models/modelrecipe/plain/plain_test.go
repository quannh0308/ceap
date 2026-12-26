package plain_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

// stored are lines the blocks wrote into run records on a stage, raw, across families and block kinds.
var stored = []string{
	"Read ceap.ds_nyc_yellow, version 2, with 962681221 rows; this run trains model version 3.",
	"Forecast features are built per fold in train: lags map[1-7:[7 14 28] 8-14:[14 21 28]], calendar and holidays.",
	"Trained 4 band models on 52 zones; rides days 1-7 gain 18.6% over last week's pattern. It forecast 34944 rows from the practice origin 2016-06-02T23:00:00.",
	"Model version 3 is the champion now (auto_promote by auto-promotion).",
	"Model version 2 is the champion now (accept by e4c88468-b0b1-702d-541b-77288b1ab048).",
	"Read the forecast model 3 made at the practice origin 2016-06-02 23:00: 17,472 zone-hours, 34,944 rows.",
	"Kept 15190 of 17472 units; set aside 2282 rule:enough_rides.",
	"Kept 5239 of 5245 units; set aside 6 trust_hold.",
	"Picked 140 of 15190 units by the bottom n per group rule.",
	"Wrote the list of 2026-12-22: 140 treated and 140 held out.",
	"Read 5245 scores of customer from score_online_retail_full_recipe_retail_repeat_buyers.",
	"Stored 5245 scored units from score_online_retail_full_recipe_retail_repeat_buyers.",
	"Stored 17472 scored units from ds_nyc_yellow__find_forecast.",
	"Version 2 changes features; up to 1 trials under 0.500 USD, 0.000 USD spent so far.",
	"0 of 1 trials beat the live setting on the same rows; the experiment has spent 0.053 of 0.500 USD.",
	"Passed its check: spike_recall 1.00 against a bar of 0.80.",
	"It learns which rows match tip_amount >= 0.2 * fare_amount.",
}

func TestEveryStoredLineReadsWithNoRawFormLeft(t *testing.T) {
	for _, s := range stored {
		got := plain.Text(s)
		if leaks := plain.Leaks(got); len(leaks) > 0 {
			t.Errorf("%q still reads %v: %q", s, leaks, got)
		}
		if again := plain.Text(got); again != got {
			t.Errorf("wording twice changed %q to %q", got, again)
		}
	}
}

func TestTheWordsOfEachRawForm(t *testing.T) {
	for raw, want := range map[string]string{
		"Kept 15190 of 17472 units; set aside 2282 rule:enough_rides.":                            "Kept 15,190 of 17,472 units; set aside 2,282 that fail the rule enough rides.",
		"Kept 5239 of 5245 units; set aside 6 trust_hold.":                                        "Kept 5,239 of 5,245 units; set aside 6 held back by a trust check.",
		"Picked 140 of 15190 units by the bottom n per group rule.":                               "Picked 140 of 15,190 units: the lowest in each group.",
		"Model version 3 is the champion now (auto_promote by auto-promotion).":                   "Model version 3 is the champion now: the accepted recipe version passed its bar again, so CEAP made it live by itself.",
		"Read 5245 scores of customer from score_online_retail_full_recipe_retail_repeat_buyers.": "Read 5,245 customer scores from the scores its model wrote.",
		"It forecast 34944 rows from the practice origin 2016-06-02T23:00:00.":                    "It forecast 34,944 rows from the practice origin 2 Jun 2016 23:00.",
		"Wrote the list of 2026-12-22: 140 treated.":                                              "Wrote the list of 22 Dec 2026: 140 treated.",
		"up to 1 trials under 0.500 USD, 0.053 of 0.500 USD":                                      "up to 1 trial under 0.50 USD, 0.05 of 0.50 USD",
		"Passed its check: spike_recall 1.00 against a bar of 0.80.":                              "Passed its check: the share of the known spikes it found was 100%, and it needs 80%.",
		"Read ceap.ds_nyc_yellow, version 2.":                                                     "Read your data table, version 2.",
	} {
		if got := plain.Text(raw); got != want {
			t.Errorf("%q\n got %q\nwant %q", raw, got, want)
		}
	}
}

func TestLeaksFindsEachRawForm(t *testing.T) {
	for _, line := range []string{"by e4c88468-b0b1-702d-541b-77288b1ab048", "at 2016-06-02", "from ds_nyc_yellow", "set aside trust_hold", "lags map[1-7:[7]]"} {
		if len(plain.Leaks(line)) == 0 {
			t.Errorf("no leak found in %q", line)
		}
	}
	if l := plain.Leaks("Off by 11% on rides a zone-hour; the same hour a week earlier is off by 14%."); len(l) > 0 {
		t.Errorf("a plain line leaks %v", l)
	}
}

func TestRepeatsFindsAWordOrPhraseSaidTwiceInARow(t *testing.T) {
	for line, want := range map[string]string{
		"It it forecasts rides.": "it", "more often than a pick of the same size of the same size.": "of the same size",
		"Kept 5 of 5 gadgets.": "", "Drift is not read. Read 4 rows.": "", "Picked 10, 10 held out.": "",
	} {
		got := strings.Join(plain.Repeats(line), ",")
		if got != want {
			t.Errorf("Repeats(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestMetricCodesReadAsWhatTheyMeasureAndRewordingIsIdempotent(t *testing.T) {
	for raw, want := range map[string]string{
		"Trained on 900 rows; AUC 0.792 vs rule 0.722 (gap +0.057 to +0.083); top-10% gain 12%.": "Trained on 900 rows; it ranks 79 of 100 pairs the right way round against the rule's 72 (6 to 8 pairs ahead); top-10% gain 12%.",
		"WAPE 11.2% on visits, days 1-7": "off by 11.2% on visits, days 1-7",
		"The picks reached it +4.3 points more often than a random pick of the same size.": "The picks reached it +4.3 percentage points more often than a random pick of the same size.",
		"It it forecasts visits.": "It forecasts visits.",
	} {
		got := plain.Text(raw)
		if got != want {
			t.Errorf("Text(%q) =\n %q, want\n %q", raw, got, want)
		}
		if again := plain.Text(got); again != got {
			t.Errorf("Text is not idempotent: %q then %q", got, again)
		}
		if leaks := plain.PageLeaks(got); len(leaks) > 0 {
			t.Errorf("Text(%q) leaves %+v", raw, leaks)
		}
	}
}

func TestAddedNamesTheRowsAStepAddedAndUnitsTakeTheNoun(t *testing.T) {
	if got := plain.Added("Wrote 140 treated and 140 held out.", 140, 280, "club visits"); !strings.Contains(got, "It added 140 held-out club visits") {
		t.Errorf("Added = %q", got)
	}
	if got := plain.Added("Kept 5 of 6.", 6, 5, "visits"); got != "Kept 5 of 6." {
		t.Errorf("a step that wrote fewer rows is left as it is: %q", got)
	}
	if got := plain.Units("It leaves out opted-out units and 4 units with no score.", "members"); got != "It leaves out opted-out members and 4 members with no score." {
		t.Errorf("Units = %q", got)
	}
}

func TestAListOfTwoItemsWithTheSameNounIsNoRepeat(t *testing.T) {
	line := "It leaves out opted-out zone-hours, zone-hours with no good score, and rows below the bar."
	if r := plain.Repeats(line); len(r) > 0 || plain.Text(line) != line {
		t.Errorf("Repeats = %v, Text = %q", r, plain.Text(line))
	}
}

func TestEachUnitTakesTheRecipeNoun(t *testing.T) {
	if got := plain.Units("Score each unit", "members"); got != "Score each of the members" {
		t.Errorf("Units = %q", got)
	}
}

func TestColumnNameUsesTheMeaningOnlyForASplitName(t *testing.T) {
	cases := []struct{ raw, meaning, want string }{
		{"d_olocation_id", "The drop-off location ID.", "drop-off location id"},
		{"amount_due", "The amount owed.", "amount due"},
		{"x_rate", "", "x rate"},
	}
	for _, c := range cases {
		if got := plain.ColumnName(c.raw, c.meaning); got != c.want {
			t.Errorf("ColumnName(%q) = %q, want %q", c.raw, got, c.want)
		}
	}
	got := plain.NameColumns("120 parcels have no k ilometre. Ask for the k ilometre id.", map[string]string{"k_ilometre_id": "The distance key."})
	if got != "120 parcels have no distance key. Ask for the distance key." {
		t.Errorf("NameColumns = %q", got)
	}
	cols := []string{"d_olocation_id", "k_symbol"}
	if len(plain.SplitNames("No d olocation.", cols)) != 1 || len(plain.SplitNames(got, cols)) != 0 || len(plain.SplitNames("same as last week's pattern", cols)) != 0 {
		t.Error("SplitNames must find a real split column name and nothing else")
	}
	if len(plain.PageLeaks("same as last week's pattern")) != 0 || len(plain.PageLeaks("orders (1 rows)")) == 0 {
		t.Error("PageLeaks must pass ordinary text and find a count of 1 with a plural noun")
	}
}

func TestAnEstimatedDistinctCountReadsAbout(t *testing.T) {
	line := "Orders by 2,013 buyers across 99,488 shops and 12 regions; about 99,488 shops."
	got := plain.Estimated(line, []int64{2013, 99488, 12})
	if got != "Orders by about 2,013 buyers across about 99,488 shops and 12 regions; about 99,488 shops." {
		t.Errorf("Estimated = %q", got)
	}
	if b := plain.BareEstimates(line, []int64{2013, 12}); len(b) != 1 || b[0] != "2,013" {
		t.Errorf("BareEstimates = %q", b)
	}
	if b := plain.BareEstimates(got, []int64{2013, 99488}); len(b) != 0 {
		t.Errorf("worded line still bare: %q", b)
	}
}

func TestALineTooDenseForAnOwnerIsCutToWhatFits(t *testing.T) {
	if n := plain.Quantities("Daily max averaged 15.0 °C in the 1870s and 17.4 °C in the 2010s, 2.4 °C higher (466,034 rows)."); n != 3 {
		t.Errorf("decades and brackets counted: %d", n)
	}
	if n := plain.Quantities("off by 11.2% for days 1 to 7, a gain of 18.6%, and off by 12.1% for days 8 to 14, a gain of 18.9%."); n != 6 {
		t.Errorf("ranges: %d", n)
	}
	line := "By band: low 36.7% of 245, mid 7.6% of 2,030, high 5.7% of 2,725, top 3.1% of 90, peak 2.0% of 50, edge 1.0% of 9."
	short, cut := plain.OwnerShort(line)
	if !cut || short != "By band: low 36.7% of 245, mid 7.6% of 2,030, high 5.7% of 2,725, top 3.1% of 90, peak 2.0% of 50, and 1 more in the fold." {
		t.Errorf("short %q", short)
	}
	if s, cut := plain.OwnerShort("Rides fell 25.9% from 2011 to 2016."); cut || s != "Rides fell 25.9% from 2011 to 2016." {
		t.Errorf("a short line was cut: %q", s)
	}
}

// unseen are raw failure texts of every layer, none of them on any list in the code: the rule is that only CEAP's
// marked words pass, so each must read as an unexpected error or the access sentence, with no identifier.
var unseen = []string{
	"FileNotFoundError: [Errno 2] No such file or directory: '/tmp/glue-job-1443705745/contracts/files/card.json'",
	"OSError: [Errno 28] No space left on device",
	"PermissionError: [Errno 13] Permission denied: '/opt/amazon/x'",
	"ClientError: An error occurred (AccessDenied) when calling the GetObject operation: User: arn:aws:sts::592791080864:assumed-role/ceap-dev-glue/GlueJobRunnerSession is not authorized to perform: s3:ListBucket",
	"transient: operation error S3: PutObject, https response error StatusCode: 403, RequestID: TT5RSF9G6EV0E33H, HostID: 2J2CLZ, api error AccessDenied",
	"Command failed with exit code 10",
	"An error occurred while calling o386.getResult. Exception thrown in awaitResult:",
	"py4j.protocol.Py4JJavaError: An error occurred while calling o99.save",
	"java.lang.OutOfMemoryError: Java heap space",
	"org.apache.spark.SparkException: Job aborted due to stage failure",
	"panic: runtime error: invalid memory address or nil pointer dereference",
	"operation error SageMaker: CreateTrainingJob, https response error StatusCode: 400, ValidationException: Endpoint x of account 592791080864 not found",
	"exit status 137",
	"Killed",
	"segmentation fault (core dumped)",
	"zq8 frobnicated the wombat at 0x7ffd",
	"ValueError: '' in outcome 'chk-churn-col2-sm' is not a column name",
	"KeyError: 'brain'",
	"TypeError: 'NoneType' object is not iterable",
	`{"SdkResponseMetadata":null,"TrainingJobStatus":"Failed","FailureReason":"AlgorithmError: , exit code: 1"}`,
}

func TestNoRawFailureTextEverReachesTheOwner(t *testing.T) {
	ids := regexp.MustCompile(`arn:aws|\d{12}|/tmp/|/opt/|RequestID|HostID|[A-Z][a-z]+Error|Exception|exit code|0x|NoneType|wombat|brain`)
	for _, raw := range unseen {
		got := plain.Failure(raw)
		ok := strings.HasPrefix(got, "A step stopped on an error CEAP did not expect") || strings.HasPrefix(got, "CEAP could not read the data this step reads: access to it was denied")
		if !ok || ids.MatchString(got) {
			t.Errorf("%q reached the owner as %q", raw, got)
		}
		if w, raw2 := plain.Worded(raw, "target", "fin_loan version 1"); !raw2 || ids.MatchString(w) || !strings.Contains(w, "marked the target") && !strings.Contains(w, "fin_loan version 1") {
			t.Errorf("the runner kept %q of %q (raw %v)", w, raw, raw2)
		}
	}
}

func TestCEAPsOwnWordedFailuresPassThroughUnchanged(t *testing.T) {
	for marked, want := range map[string]string{
		"BlockError: the train window has 27 positives and 381 negatives; it needs 500 of each": "The train window has 27 positives and 381 negatives; it needs 500 of each",
		"permanent: the send block has no output of arm to read":                                "The send block has no output of arm to read",
		"refused: the chain check refused the run before any spend: blocks.target: the target block reads fin_loan version 1, and the current data version of fin_loan is 2; set version 2": "The chain check refused the run before any spend: blocks.target: the target block reads fin loan version 1, and the current data version of fin loan is 2; set version 2",
		"recipe train candidates did not start: the compute budget of dev is reached: 4.00 of 4.00 USD this month; an admin of dev can raise it":                                            "Recipe train candidates did not start: the compute budget of dev is reached: 4.00 of 4.00 USD this month; an admin of dev can raise it",
	} {
		if got := plain.Failure(marked); got != want {
			t.Errorf("%q read %q, want %q", marked, got, want)
		}
		if w, raw := plain.Worded(marked, "train", ""); raw || w != strings.TrimSpace(marked) {
			t.Errorf("the runner changed CEAP's words %q to %q (raw %v)", marked, w, raw)
		}
	}
	legacy := "the chain check refused the run before any spend: blocks.send: version 1 is not stored: RECIPE#s50p3-zone-note/BLOCK#send#000001: not found"
	if got := plain.Failure(legacy); strings.Contains(got, "RECIPE#") || !strings.HasPrefix(got, "The chain check refused") {
		t.Errorf("a stored refusal kept its store key or lost its words: %q", got)
	}
	if got := plain.Failure("permanent: the endpoint x replied in the wrong shape: the reply is not JSON with a scores list: json: cannot unmarshal array into Go value of type main.endpointReply"); strings.Contains(got, "json:") || strings.Contains(got, "main.") {
		t.Errorf("a worded failure kept a decoder error: %q", got)
	}
}

// TestAMarkedMessageNeverCarriesSDKText: CEAP's words that wrap an AWS call's error keep CEAP's words and read the
// wrapped error by its kind, whatever SDK or runtime wrote it.
func TestAMarkedMessageNeverCarriesSDKText(t *testing.T) {
	raw := regexp.MustCompile(`arn:aws|\d{12}|/tmp/|s3://|RequestID|Request ID|Exception|[A-Z][A-Za-z]*Error\b|\(Service: |Error Code:|operation error|api error`)
	for marked, keep := range map[string]string{
		"permanent: the block job wrote no output: operation error S3: GetObject, https response error StatusCode: 404, RequestID: X, api error NoSuchKey":        "the block job wrote no output: something it needs was not found",
		"permanent: trial: HTTPClientError: An HTTP Client raised an unhandled exception: stopped at twice its estimate (122 s)":                                  "trial: an error CEAP did not expect",
		"permanent: the lake query failed: InvalidRequestException: line 1:8: Column 'x' cannot be resolved":                                                      "the lake query failed: an error CEAP did not expect",
		"BlockError: own-fit on sagemaker: Rate exceeded (Service: AmazonSageMaker; Status Code: 400; Error Code: ThrottlingException; Request ID: 9f)":           "own-fit on sagemaker: AWS asked CEAP to slow down",
		"permanent: side input pairs: operation error DynamoDB: GetItem, AccessDeniedException: User: arn:aws:sts::592791080864:assumed-role/r is not authorized": "access to it was denied",
		"refused: recipe version 1 cannot be read: RECIPE#x/VERSION#000001: not found":                                                                            "recipe version 1 cannot be read",
	} {
		got := plain.Failure(marked)
		if raw.MatchString(got) || !strings.Contains(strings.ToLower(got), strings.ToLower(keep)) {
			t.Errorf("%q read %q, want it to keep %q", marked, got, keep)
		}
		if line := plain.Text(marked); raw.MatchString(line) {
			t.Errorf("a shown line kept SDK text: %q", line)
		}
	}
}

func TestKnownSageMakerAndIAMErrorsReadByKind(t *testing.T) {
	for raw, want := range map[string]string{
		"a2c-own-fit on sagemaker: Could not assume role arn:aws:iam::592791080864:role/ceap/dev/app/a2c-own-fit-f8a33b2e4d93. Please ensure that the role exists and allows principal 'sagemaker.amazonaws.com' to assume the role. (Service: AmazonSageMaker; Status Code: 400; Error Code: ValidationException; Request ID: 4980cd47-11; Proxy: null)": "a2c-own-fit on sagemaker: SageMaker could not use the app's install role a2c-own-fit after 7 tries over about 5 minutes",
		"xgboost on sagemaker: ResourceLimitExceeded: The account-level service limit 'ml.m5.xlarge for training job usage' is 0 Instances": "xgboost on sagemaker: SageMaker has no room for this job in the account's quota",
	} {
		got := plain.Text(raw)
		if !strings.HasPrefix(got, want) || strings.Contains(got, "arn:") || strings.Contains(got, "592791080864") || strings.Contains(got, "Request ID") {
			t.Errorf("%q read %q", raw, got)
		}
	}
}

func TestAKnownRawKindReadsByItsKindAndADecoderOrKeyNeverEatsWords(t *testing.T) {
	assume := "SageMaker.ValidationException: Could not assume role arn:aws:iam::592791080864:role/ceap/dev/app/rc6-fit. Please ensure the role exists. (Service: AmazonSageMaker; Request ID: x)"
	if got := plain.Failure(assume); !strings.HasPrefix(got, "SageMaker could not use the app's install role rc6-fit after 7 tries") || strings.Contains(got, "arn:") {
		t.Errorf("read %q", got)
	}
	if w, raw := plain.Worded(assume, "train", ""); !raw || plain.Failure(w) != plain.Failure(assume) {
		t.Errorf("the runner kept %q, which reads %q", w, plain.Failure(w))
	}
	for line, want := range map[string]string{
		"permanent: the block job wrote no output: read executions/r-chk-json/data/output.json: operation error S3: GetObject, https response error StatusCode: 404, RequestID: X, api error NoSuchKey": "The block job wrote no output: read a stored file: something it needs was not found",
		"permanent: the main input is not JSON: invalid character ',' after top-level value":                                                                                                            "The main input is not JSON: it is not valid JSON",
		"refused: block features of run r-chk-rc6-main-not-json: not found":                                                                                                                             "Block features of run r-chk-rc6-main-not-json: not found",
	} {
		if got := plain.Failure(line); !strings.HasPrefix(got, want) {
			t.Errorf("%q read %q, want %q", line, got, want)
		}
	}
}

// TestNoOwnerMessageIsLeftWithoutASubject fails when the scrub leaves an owner message empty or opening on punctuation,
// for every raw and worded text the tests know and for messages whose subject is all raw text.
func TestNoOwnerMessageIsLeftWithoutASubject(t *testing.T) {
	texts := append([]string{
		"RECIPE#chk6rc-hdfs/VERSION#000099: not found",
		": not found",
		"arn:aws:iam::592791080864:role/x: AccessDenied",
		"executions/r-1/data/output.json",
		"refused: recipe version 99 cannot be read: RECIPE#chk6rc-hdfs/VERSION#000099: not found",
		"permanent: RECIPE#x/BLOCK#features#000001: not found",
	}, unseen...)
	for _, raw := range texts {
		for _, got := range []string{plain.Failure(raw), plain.Scrub(raw), plain.Text(raw)} {
			if strings.TrimSpace(got) == "" || strings.ContainsAny(got[:1], ":;,.-") {
				t.Errorf("%q left the owner %q", raw, got)
			}
		}
	}
	if got := plain.Scrub("RECIPE#chk6rc-hdfs/VERSION#000099: not found"); got != "recipe chk6rc-hdfs version 99: not found" {
		t.Errorf("a store key did not become its subject: %q", got)
	}
	if plain.Scrub("") != "" {
		t.Error("an empty field gained words")
	}
}

// TestADumpIsNeverAnOwnerLine: a JSON object or list, a Go map or struct print, or a line holding a run record's JSON
// reads in words on every path, and the empty-message fallback is what keeps an all-raw line from reading "".
func TestADumpIsNeverAnOwnerLine(t *testing.T) {
	glue := `{"AllocatedCapacity":2,"Arguments":{"--plan":"{\"dataset\":\"weather\"}","--run id":"a5e044e5"},"ErrorMessage":"Command failed with exit code 1","JobRunState":"FAILED"}`
	for _, raw := range []string{glue, "the model run stopped: " + glue, `[{"a":1}]`, "map[code:500 msg:boom]", "&{Code:500 Message:boom}",
		"permanent: the job failed: " + glue} {
		for _, got := range []string{plain.Failure(raw), plain.Scrub(raw), plain.Text(raw)} {
			if got == "" || strings.ContainsAny(got[:1], "{[&(:;,.-") || strings.Contains(got, "AllocatedCapacity") || strings.Contains(got, `":`) {
				t.Errorf("%q reached the owner as %q", raw, got)
			}
		}
	}
	for _, allRaw := range []string{"RequestId: 1A2B3C", "RequestID: X, HostID: Y", "arn:aws:iam::592791080864:role/x"} {
		if got := plain.Scrub(allRaw); got != "the step could not finish; the stage's logs have the details" && !strings.HasPrefix(got, "an AWS resource") {
			t.Errorf("%q scrubbed to %q, not the fallback", allRaw, got)
		}
	}
	if got := plain.Scrub("RequestId: 1A2B3C"); got != "the step could not finish; the stage's logs have the details" {
		t.Errorf("an all-raw line did not read the fallback: %q", got)
	}
	want := `The endpoint x replied in the wrong shape: the reply has no scores list`
	if got := plain.Failure(`permanent: the endpoint x replied in the wrong shape: the reply has no scores list; it must be {"scores": [{"__h": ..., "score": ...}]}`); got != want {
		t.Errorf("a stored sentence with a shape dump kept the dump or lost CEAP's words before it: %q", got)
	}
}

func TestALineOpeningOnAnyNonWordCharacterGetsItsSubject(t *testing.T) {
	for _, raw := range []string{"> the select block names no rule", "* the select block names no rule", "} the select block names no rule", "| the select block names no rule", "\" the select block names no rule", "' the select block names no rule", "` the select block names no rule"} {
		if got := plain.Scrub(raw); got != "the select block names no rule" {
			t.Errorf("%q scrubbed to %q", raw, got)
		}
	}
}

func TestADumpInsideCEAPsWordsKeepsTheWords(t *testing.T) {
	glue := `{"AllocatedCapacity":2,"Arguments":{"--run id":"x"},"ErrorMessage":"Command failed with exit code 1","JobRunState":"FAILED"}`
	if got := plain.Failure("permanent: the job failed: " + glue); got != "The job failed: an error CEAP did not expect; the stage's logs have it" {
		t.Errorf("read %q", got)
	}
}

// TestOnlyCEAPsOwnWordsReachTheOwner fails when a short JSON object, a Go map, a struct print, a pointer print, a list
// or a marked dump comes back in the owner's words, alone or after CEAP's words, on Failure, Scrub and Text; CEAP's
// words before the wrapped text stay, and a quoted value or a {{placeholder}} of CEAP's own is kept.
func TestOnlyCEAPsOwnWordsReachTheOwner(t *testing.T) {
	data := []string{`{"Error":"x"}`, `{"Error":"Glue.JobRunFailed","Cause":"boom"}`, "map[Code:500 Msg:boom]", "&{Code:500 Msg:boom}",
		"{Code:500 Msg:boom}", "[1 2 3]", "(*errors.errorString)(0xc000010250)", "ValidationError: x", "exit status 2"}
	for _, d := range data {
		for _, in := range []string{d, "permanent: " + d, "BlockError: " + d, "permanent: the job failed: " + d, "the job failed: " + d + "; retry later"} {
			checkOwnWords(t, in)
		}
	}
	for in, want := range map[string]string{
		`"nosuchflow" is not one of the values this field takes`: `"nosuchflow" is not one of the values this field takes`,
		"must read the dataset through {{dataset}}":              "must read the dataset through {{dataset}}",
	} {
		if got := plain.Scrub(in); got != want {
			t.Errorf("CEAP's own words changed: %q -> %q", in, got)
		}
	}
}

var leak = regexp.MustCompile(`[{}\[\]&]|Error"|Msg:|Code:500|0xc0|ValidationError|exit status`)

func checkOwnWords(t *testing.T, in string) {
	t.Helper()
	for name, got := range map[string]string{"Failure": plain.Failure(in), "Scrub": plain.Scrub(in), "Text": plain.Text(in)} {
		if leak.MatchString(got) || got == "" {
			t.Errorf("%s(%q) = %q", name, in, got)
		}
		if strings.Contains(in, "the job failed: ") && name != "Failure" && !strings.Contains(got, "the job failed") {
			t.Errorf("%s(%q) lost CEAP's words: %q", name, in, got)
		}
	}
}

// TestAMarkedCEAPSentenceWithNoWrappedErrorReachesTheOwnerUnchanged: the `permanent: ` mark stays the mark CEAP's
// worded errors carry, and a marked sentence with nothing wrapped reads as written (Failure starts it with a capital).
func TestAMarkedCEAPSentenceWithNoWrappedErrorReachesTheOwnerUnchanged(t *testing.T) {
	for _, words := range []string{"this run was stopped before it finished. The blocks after the last one shown did not run",
		"no one approved this run in 7 days, so it expired", "this run's flow failed outside its blocks and recorded no reason"} {
		if got := plain.Scrub("permanent: " + words); got != words {
			t.Errorf("Scrub changed %q to %q", words, got)
		}
		if got := plain.Failure("permanent: " + words); got != strings.ToUpper(words[:1])+words[1:] {
			t.Errorf("Failure changed %q to %q", words, got)
		}
		if _, ok := plain.Owned("permanent: " + words); !ok {
			t.Errorf("the permanent: mark no longer marks CEAP's words: %q", words)
		}
	}
}

func TestTheJudgeJobsOwnExitCodeWordsStay(t *testing.T) {
	in := "app on sagemaker: its training job stopped with exit code 1; the job's own log on this stage has its reason"
	if got := plain.Scrub(in); got != in {
		t.Errorf("read %q", got)
	}
	if got := plain.Scrub("permanent: Command failed with exit code 10"); strings.Contains(got, "exit code") {
		t.Errorf("Glue's raw exit text stayed: %q", got)
	}
}

func TestTheDigitsOfAnIdStayWholeAndOnlyStandaloneCountsAreGrouped(t *testing.T) {
	names := []string{
		"ceap-dev-r-01MAQZ3PMJ4T2641J29HCAEVBV-xgboost-sagemaker",
		"r-01MAQZ3PMJ4T2641J29HCAEVBV",
		"ceap-dev-r-123456789012-xgboost",
		"jr_0123456789abcdef1234567",
		"algo-1-1798248691",
		"ceap-dev-r-2026-12-26-train",
		"model-20261226",
		"build/run12345.log",
	}
	for _, name := range names {
		line := "the SageMaker training job " + name + " ran past its time limit of 2 minutes, so SageMaker stopped it"
		for kind, got := range map[string]string{"Text": plain.Text(line), "Failure": plain.Failure("permanent: " + line), "Scrub": plain.Scrub("permanent: " + line)} {
			if !strings.Contains(got, name) {
				t.Errorf("%s changed the name %q: %q", kind, name, got)
			}
		}
	}
	if got := plain.Text("it read 1234567 rows, then 12345."); got != "it read 1,234,567 rows, then 12,345." {
		t.Errorf("standalone counts are not grouped: %q", got)
	}
	if got := plain.Text("the job stopped on 2026-12-26."); !strings.Contains(got, "26 Dec 2026") {
		t.Errorf("a standalone date is not worded: %q", got)
	}
	if got := plain.Scrub("permanent: the role in account 592791080864 cannot read it"); strings.Contains(got, "592791080864") {
		t.Errorf("a standalone account id reached the owner: %q", got)
	}
	arn := "the job arn:aws:sagemaker:us-east-1:592791080864:training-job/ceap-dev-r-01MAQZ3PMJ4T2641J29HCAEVBV-xgboost failed"
	if got := plain.Text(arn); strings.Contains(got, ",641") || strings.Contains(got, "592,791") {
		t.Errorf("an ARN's digits were grouped: %q", got)
	}
}

func TestCEAPsEarlierUnmarkedRunSentencesReadAsItsOwnWords(t *testing.T) {
	for stored, want := range map[string]string{
		"This run was stopped before it finished. The blocks after the last one shown did not run.":                         "This run was stopped before it finished. The blocks after the last one shown did not run.",
		"This run passed the time limit of a recipe flow and was stopped. The blocks after the last one shown did not run.": "This run passed the time limit of a recipe flow and was stopped. The blocks after the last one shown did not run.",
		"This run's flow failed outside its blocks and recorded no reason. The stage's logs have the details.":              "This run's flow failed outside its blocks and recorded no reason. The stage's logs have the details.",
		"expired: no one approved in 7 days":                                               "No one approved this run in 7 days, so it expired.",
		"resumed as r-01MAQXVC2NDQDVDWABQ2CE0YZ4":                                          "Resumed as r-01MAQXVC2NDQDVDWABQ2CE0YZ4",
		"the chain check refused the run before any spend: the recipe has no live version": "The chain check refused the run before any spend: the recipe has no live version",
	} {
		if _, ok := plain.Owned(stored); !ok {
			t.Errorf("CEAP's earlier sentence is not read as its own: %q", stored)
		}
		if got := plain.Failure(stored); got != want {
			t.Errorf("Failure(%q) = %q, want %q", stored, got, want)
		}
	}
	if _, ok := plain.Owned("expired: no one approved in 7 days; {\"Error\":\"x\"}"); ok {
		t.Error("an earlier sentence with text after it is read as CEAP's own")
	}
}

func TestTheGuardTurnsWordsCEAPDidNotWriteIntoTheGenericSentence(t *testing.T) {
	leak := "Quokka leak marker zv connect refused by wombat"
	for _, w := range []string{
		"permanent: the recipe cannot be read: get recipe shop version 1: " + leak,
		"permanent: the pairs are not stored: get recipe shop: " + leak,
		"permanent: the accept did not move the live version: get recipe shop: " + leak,
		`permanent: the block job's output is not JSON: {"block":"data","carry":{"data":"` + leak + `"}}`,
		"BlockError: the block app job could not start: " + leak,
		"BlockError: the transform failed: " + leak,
		"BlockError: " + leak,
		"permanent: the job failed: dial tcp 10.0.12.7:443: connect: connection refused",
		"permanent: the job failed: runtime error: invalid memory address or nil pointer dereference",
	} {
		got, replaced := plain.Guard(w, "data")
		if !replaced || strings.Contains(got, "Quokka") || strings.Contains(got, "dial") || !strings.Contains(got, "did not expect") {
			t.Errorf("Guard(%q) = %q, %v; want CEAP's generic sentence", w, got, replaced)
		}
		if f := plain.Failure(w); strings.Contains(f, "Quokka") || strings.Contains(f, "dial") || strings.Contains(f, "nil pointer") {
			t.Errorf("Failure(%q) = %q", w, f)
		}
	}
	for _, w := range []string{
		"permanent: the pairs of version 3 are not stored: something it needs was not found",
		"permanent: the recipe cannot be read: an error CEAP did not expect; the stage's logs have it",
		"BlockError: the block app job did not succeed; the job's logs have the reason",
		"permanent: No one approved this run in 7 days, so it expired.",
	} {
		if got, replaced := plain.Guard(w, "data"); replaced || got != w {
			t.Errorf("Guard changed CEAP's own words %q to %q", w, got)
		}
	}
}
