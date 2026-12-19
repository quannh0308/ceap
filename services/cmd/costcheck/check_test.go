package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var checkNow = time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)

type fakeExplorer struct {
	state    string
	stateErr error
	bill     float64
	asked    string
}

func (f *fakeExplorer) TagState(context.Context, string) (string, error) { return f.state, f.stateErr }

func (f *fakeExplorer) StageCost(_ context.Context, key, value string, start, end time.Time) (float64, error) {
	f.asked = key + "=" + value + " " + start.Format(ceDay) + ".." + end.Format(ceDay)
	return f.bill, nil
}

type fakeBook struct {
	days  []store.CostDay
	put   []store.MonthCheck
	asked string
}

func (b *fakeBook) ReadDays(_ context.Context, family string, first, last time.Time) ([]store.CostDay, error) {
	b.asked = family + " " + first.Format(ceDay) + ".." + last.Format(ceDay)
	return b.days, nil
}

func (b *fakeBook) PutMonth(_ context.Context, c store.MonthCheck) error {
	b.put = append(b.put, c)
	return nil
}

func checkWith(t *testing.T, e *fakeExplorer) (store.MonthCheck, *fakeBook) {
	t.Helper()
	b := &fakeBook{days: []store.CostDay{{Day: "2026-11-03", GlueUSD: 30}, {Day: "2026-11-20", AthenaUSD: 4, Storage: map[string]store.StorageLine{"nyc_yellow.s3tables": {USD: 1}}}}}
	c, err := Check(context.Background(), Deps{Explorer: e, Book: b, Stage: "dev", Now: func() time.Time { return checkNow }})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.put) != 1 || b.put[0] != c || b.asked != "_all 2026-11-01..2026-11-30" || c.Month != "2026-11" || c.LedgerUSD != 35 || c.DaysInBook != 2 {
		t.Fatalf("check %+v book %+v", c, b)
	}
	return c, b
}

func TestTheCheckSaysHowMuchOfTheBillTheLedgerCovers(t *testing.T) {
	e := &fakeExplorer{state: TagActive, bill: 50}
	c, _ := checkWith(t, e)
	if c.State != StateChecked || c.Ratio != 0.7 || c.Words != "CEAP's own records cover 70% of this stage's AWS bill last month." || e.asked != "ceap:stage=dev 2026-11-01..2026-12-01" {
		t.Fatalf("%+v asked %s", c, e.asked)
	}
}

func TestALinkedAccountWithoutTheTagSaysTheCheckIsOffAndHowToTurnItOn(t *testing.T) {
	err := &CEError{Status: 400, Code: "AccessDeniedException", Message: "Failed to list Cost Allocation Tags: Linked account doesn't have access to cost allocation tags."}
	c, _ := checkWith(t, &fakeExplorer{stateErr: err})
	if c.State != StateLinked || c.Ratio != 0 || !strings.Contains(c.Words, "linked account") || !strings.Contains(c.Words, "Cost allocation tags, select ceap:stage and choose Activate") {
		t.Fatalf("%+v", c)
	}
}

func TestALinkedAccountWhoseTagThePayerTurnedOnIsChecked(t *testing.T) {
	err := &CEError{Code: "AccessDeniedException", Message: "Linked account doesn't have access to cost allocation tags."}
	if c, _ := checkWith(t, &fakeExplorer{stateErr: err, bill: 70}); c.State != StateChecked || c.Ratio != 0.5 {
		t.Fatalf("%+v", c)
	}
}

func TestATagThatIsNotOnOrABillOfZeroIsSaidInWords(t *testing.T) {
	for _, state := range []string{"", "Inactive"} {
		if c, _ := checkWith(t, &fakeExplorer{state: state, bill: 99}); c.State != StateTagOff || c.BillUSD != 0 || !strings.Contains(c.Words, "is not turned on") {
			t.Fatalf("%q: %+v", state, c)
		}
	}
	if c, _ := checkWith(t, &fakeExplorer{state: TagActive}); c.State != StateNoBill || !strings.Contains(c.Words, "no cost for ceap:stage dev in 2026-11") {
		t.Fatalf("%+v", c)
	}
}

func TestAnyOtherRefusalFailsTheRun(t *testing.T) {
	b := &fakeBook{}
	_, err := Check(context.Background(), Deps{Explorer: &fakeExplorer{stateErr: &CEError{Code: "ThrottlingException"}}, Book: b, Stage: "dev", Now: func() time.Time { return checkNow }})
	if err == nil || len(b.put) != 0 {
		t.Fatalf("err %v put %v", err, b.put)
	}
}

type replay struct {
	status int
	body   string
	req    *http.Request
}

func (r *replay) Do(req *http.Request) (*http.Response, error) {
	r.req = req
	return &http.Response{StatusCode: r.status, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

func TestTheClientSignsCostExplorerCallsAndReadsItsAnswers(t *testing.T) {
	creds := aws.NewCredentialsCache(aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}, nil
	}))
	r := &replay{status: 200, body: `{"ResultsByTime":[{"Total":{"UnblendedCost":{"Amount":"12.5","Unit":"USD"}}}]}`}
	c := CostExplorer{HTTP: r, Credentials: creds, Now: func() time.Time { return checkNow }}
	usd, err := c.StageCost(context.Background(), TagKey, "dev", checkNow.AddDate(0, -1, -1), checkNow.AddDate(0, 0, -1))
	if err != nil || usd != 12.5 || r.req.Header.Get("X-Amz-Target") != "AWSInsightsIndexService.GetCostAndUsage" || !strings.Contains(r.req.Header.Get("Authorization"), "/us-east-1/ce/aws4_request") {
		t.Fatalf("usd %v err %v headers %v", usd, err, r.req.Header)
	}
	r.body = `{"CostAllocationTags":[{"TagKey":"ceap:stage","Type":"UserDefined","Status":"Active"}]}`
	if s, err := c.TagState(context.Background(), TagKey); s != TagActive || err != nil {
		t.Fatalf("state %q err %v", s, err)
	}
	r.status, r.body = 400, `{"__type":"com.amazonaws#AccessDeniedException","Message":"Failed to list Cost Allocation Tags: Linked account doesn't have access to cost allocation tags."}`
	_, err = c.TagState(context.Background(), TagKey)
	var ce *CEError
	if !Linked(err) || !errors.As(err, &ce) || ce.Code != "AccessDeniedException" {
		t.Fatalf("err %v", err)
	}
}

func TestTheEnvNamesTheStageAndTheTable(t *testing.T) {
	if _, _, err := readEnv(func(string) string { return "" }); err == nil {
		t.Fatal("an empty env must fail")
	}
	env := map[string]string{"CEAP_STAGE": "dev", "CEAP_TABLE_NAME": "ceap-dev-state"}
	if s, tb, err := readEnv(func(k string) string { return env[k] }); s != "dev" || tb != "ceap-dev-state" || err != nil {
		t.Fatal(s, tb, err)
	}
}

// TestLiveCostExplorerOnDev reads the dev account's tag state and bill, read-only, when CEAP_LIVE_CE=1.
func TestLiveCostExplorerOnDev(t *testing.T) {
	if os.Getenv("CEAP_LIVE_CE") != "1" {
		t.Skip("set CEAP_LIVE_CE=1 with a dev profile to read Cost Explorer")
	}
	cfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := CostExplorer{HTTP: http.DefaultClient, Credentials: cfg.Credentials, Now: time.Now}
	state, err := c.TagState(context.Background(), TagKey)
	t.Logf("tag state %q linked %v err %v", state, Linked(err), err)
	now := time.Now().UTC()
	end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	usd, err := c.StageCost(context.Background(), TagKey, "dev", end.AddDate(0, -1, 0), end)
	t.Logf("bill of ceap:stage=dev last month %v err %v", usd, err)
	if err != nil {
		t.Fatal(err)
	}
}
