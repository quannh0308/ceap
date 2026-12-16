package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

func s(v string) *types.AttributeValueMemberS { return &types.AttributeValueMemberS{Value: v} }

type fakeScan struct {
	items []item
	err   error
}

func (f fakeScan) Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	return &dynamodb.ScanOutput{Items: f.items}, f.err
}

type memStore map[string][]byte

func (m memStore) PutEntry(_ context.Context, pk, sk string, body []byte, _ string, _ time.Time) error {
	if _, ok := m[pk+sk]; ok {
		return audit.ErrExists
	}
	m[pk+sk] = body
	return nil
}

func (m memStore) ListUnitEntries(context.Context, []string, string, int) (bodies [][]byte, last string, err error) {
	return nil, "", nil
}

func (m memStore) ListEntries(context.Context, string, string, int) (bodies [][]byte, last string, err error) {
	return nil, "", nil
}

func fixtures() []item {
	return []item{
		{"pk": s("PROPOSAL#olist#cut-bad-reviews"), "sk": s("LATEST"), "body": s(`{"decisions":[{"decision":"accept","at":"2026-12-15T17:02:38Z","actor":"sub-1","started":["campaign-reviews"]}]}`)},
		{"pk": s("PROGRAM#olist-review-request"), "sk": s("RUN#r1"), "runId": s("r1"), "programId": s("olist-review-request"), "status": s("succeeded"), "approvedBy": s("sub-2"), "approvedAt": s("2026-12-01T10:00:00Z")},
		{"pk": s("BRAIN#olist"), "sk": s("LATEST"), "body": s(`{"models":[{"name":"review-writer","state":"champion","trainedAt":"2026-12-15T18:17:58Z"},{"name":"repurchase","state":"rejected"}]}`)},
		{"pk": s("AUDIT#dev"), "sk": s("AT#2026-12-11T08:00:00Z#x1"), "actor": s("agent"), "action": s("propose"), "target": s("proposal p1"), "at": s("2026-12-11T08:00:00Z")},
		{"pk": s("DATASET#olist"), "sk": s("V#1")},
	}
}

func TestCopyLegacyOnceMarksEveryEntry(t *testing.T) {
	m := memStore{}
	tr := audit.Trail{Store: m, Account: "dev", Now: time.Now}
	copied, skipped, err := copyLegacy(context.Background(), fakeScan{items: fixtures()}, "t", tr)
	if err != nil || copied != 4 || skipped != 0 {
		t.Fatalf("copied %d skipped %d err %v", copied, skipped, err)
	}
	for k, body := range m {
		if !strings.Contains(string(body), `"legacy":true`) || !strings.Contains(string(body), "from before the audit trail") {
			t.Errorf("%s: %s", k, body)
		}
	}
	copied, skipped, err = copyLegacy(context.Background(), fakeScan{items: fixtures()}, "t", tr)
	if err != nil || copied != 0 || skipped != 4 {
		t.Fatalf("second copy: copied %d skipped %d err %v", copied, skipped, err)
	}
	if _, _, err := copyLegacy(context.Background(), fakeScan{err: errors.New("boom")}, "t", tr); err == nil {
		t.Fatal("want scan error")
	}
}

func TestLegacyEntriesNameTheProgram(t *testing.T) {
	got := legacyEntries(fixtures()[0])
	if len(got) != 1 || got[0].Object.Program != "campaign-reviews-olist" || got[0].Verb != "accept" {
		t.Fatalf("%+v", got)
	}
	rejected := fixtures()[1]
	rejected["status"] = s("rejected")
	if got := legacyEntries(rejected); got[0].Verb != "reject_run" {
		t.Fatal(got[0].Verb)
	}
	if legacyEntries(item{"pk": s("PROPOSAL#a#b"), "body": s("nope")}) != nil || legacyEntries(item{"pk": s("BRAIN#a"), "sk": s("LATEST"), "body": s("x")}) != nil {
		t.Fatal("bad bodies give no entries")
	}
	if !readTime("nope").IsZero() {
		t.Fatal("bad time")
	}
}
