package need

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCheckOwner(t *testing.T) {
	cases := []struct {
		owner Owner
		ok    bool
	}{
		{Owner{Channel: ChannelCopy}, true},
		{Owner{Channel: ChannelHandOff}, true},
		{Owner{Channel: ChannelWebhook, URL: "https://hooks.example.com/data"}, true},
		{Owner{Channel: ChannelWebhook, URL: "http://hooks.example.com/data"}, false},
		{Owner{Channel: ChannelWebhook}, false},
		{Owner{Channel: "fax"}, false},
	}
	for _, c := range cases {
		err := CheckOwner(c.owner)
		if (err == nil) != c.ok {
			t.Errorf("CheckOwner(%+v) = %v", c.owner, err)
		}
		if err != nil && !errors.Is(err, ErrBadRequest) {
			t.Errorf("CheckOwner(%+v) error %v is not a bad request", c.owner, err)
		}
	}
}

func TestRequestFileKey(t *testing.T) {
	if got := RequestFileKey("retail", "template:contact"); got != "handoff/needs/retail/template-contact.jsonl" {
		t.Fatalf("key %s", got)
	}
	if strings.HasSuffix(RequestFileKey("retail", "x"), ".receipts.jsonl") {
		t.Fatal("a request file must not look like a receipts file")
	}
}

func TestReadTokenTarget(t *testing.T) {
	id, err := ReadTokenTarget(TokenRun("retail"))
	if err != nil || id != "retail" {
		t.Fatalf("%s %v", id, err)
	}
	for _, bad := range []string{"run-1", TokenPrefix} {
		if _, err := ReadTokenTarget(bad); !errors.Is(err, ErrNotNeedTarget) {
			t.Errorf("ReadTokenTarget(%s) = %v", bad, err)
		}
	}
}

func TestBuildRequestRow(t *testing.T) {
	n := Need{ID: "template:contact", What: "No customer email", Why: "to ask customers", Rows: 1200,
		Unlocks: []string{"review-request"}, Suggested: &Suggestion{Column: "customer_email", Type: "string", Personal: true}}
	row := BuildRequestRow(n, "retail", "/data/retail", "tok", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	body, err := EncodeRequestRow(row)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(body, &back); err != nil {
		t.Fatal(err)
	}
	if back["receiptToken"] != "tok" || back["suggestedColumn"] != "customer_email" || back["expiresAt"] != "2027-01-01T00:00:00Z" {
		t.Fatalf("row %v", back)
	}
	if !strings.Contains(row.Text, "Reach: 1,200 rows") || !strings.HasSuffix(string(body), "\n") {
		t.Fatalf("text %q", row.Text)
	}
}

func TestAnswerRequestKeepsChannel(t *testing.T) {
	sent := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	n := Need{ID: "template:contact", Status: StatusOpen,
		Request: &Request{NeedID: "template:contact", Channel: ChannelHandOff, Status: RequestOpen, SentAt: sent}}
	r, err := AnswerRequest(n, " accepted ", "owner", sent.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if r.Channel != ChannelHandOff || r.Status != RequestAccepted || !r.SentAt.Equal(sent) || r.UpdatedBy != "owner" {
		t.Fatalf("request %+v", r)
	}
	for _, bad := range []string{"open", "delivered", ""} {
		if _, err := AnswerRequest(n, bad, "owner", sent); !errors.Is(err, ErrBadRequest) {
			t.Errorf("AnswerRequest(%q) = %v", bad, err)
		}
	}
	n.Request = nil
	if _, err := AnswerRequest(n, RequestAccepted, "owner", sent); !errors.Is(err, ErrBadRequest) {
		t.Errorf("answer without a request = %v", err)
	}
}
