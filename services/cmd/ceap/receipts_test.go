package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

type fakeReceipts struct {
	posted []gen.ResultSubmission
	reject string
}

func (f *fakeReceipts) PostResult(_ context.Context, req gen.ResultSubmission) (gen.ResultCaptured, error) {
	if req.Token == f.reject {
		return gen.ResultCaptured{}, errors.New("token expired")
	}
	f.posted = append(f.posted, req)
	return gen.ResultCaptured{}, nil
}

func TestSendReceiptsPostsEachLineAsAReceipt(t *testing.T) {
	file := `{"receiptToken":"a","status":"sent"}

{"receiptToken":"b","status":"skipped","reason":"opted out"}
{"receiptToken":"c","status":"sent"}
`
	api := &fakeReceipts{}
	var stdout, stderr bytes.Buffer
	if code := sendReceipts(context.Background(), api, strings.NewReader(file), &stdout, &stderr); code != 0 {
		t.Fatalf("code %d stderr %s", code, stderr.String())
	}
	if len(api.posted) != 3 || api.posted[1].Kind != gen.Receipt || *api.posted[1].Answer != "skipped" {
		t.Fatalf("posted %+v", api.posted)
	}
	if got := strings.TrimSpace(stdout.String()); got != "receipts sent: sent 2, skipped 1; rejected 0" {
		t.Fatalf("stdout %q", got)
	}
}

func TestSendReceiptsReportsBadLinesAndFails(t *testing.T) {
	file := "not json\n{\"status\":\"sent\"}\n{\"receiptToken\":\"old\",\"status\":\"sent\"}\n{\"receiptToken\":\"d\",\"status\":\"failed\"}\n"
	api := &fakeReceipts{reject: "old"}
	var stdout, stderr bytes.Buffer
	if code := sendReceipts(context.Background(), api, strings.NewReader(file), &stdout, &stderr); code != 1 {
		t.Fatalf("code %d", code)
	}
	for _, want := range []string{"line 1:", "line 2: a receipt needs", "line 3: post receipt: token expired"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr %q lacks %q", stderr.String(), want)
		}
	}
	if !strings.Contains(stdout.String(), "failed 1; rejected 3") {
		t.Fatalf("stdout %q", stdout.String())
	}
}

func TestRunReceiptsNeedsSendAFileAndAStage(t *testing.T) {
	for _, args := range [][]string{{}, {"send"}, {"list", "f.jsonl", "--stage", "dev"}, {"send", "f.jsonl"}} {
		if code := runReceipts(context.Background(), args); code != 2 {
			t.Fatalf("args %v: code %d", args, code)
		}
	}
}
