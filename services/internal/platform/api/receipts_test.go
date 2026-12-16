package api

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type fakeReceiptFiles struct {
	body string
	err  error
	keys []string
}

func (f *fakeReceiptFiles) OpenReceiptsFile(_ context.Context, key string) (io.ReadCloser, error) {
	f.keys = append(f.keys, key)
	return io.NopCloser(strings.NewReader(f.body)), f.err
}

func TestCaptureReceiptsFile(t *testing.T) {
	line := `{"receiptToken":"` + answerToken("a1", fixedNow.Add(time.Hour)) + `","status":"sent"}`
	cases := []struct {
		name, key string
		files     *fakeReceiptFiles
		want      error
		opened    int
	}{
		{"read and capture", "handoff/win-back/r1.receipts.jsonl", &fakeReceiptFiles{body: line}, nil, 1},
		{"not under handoff", "landing/r1.receipts.jsonl", &fakeReceiptFiles{}, ErrNotReceiptsFile, 0},
		{"the hand-off file itself", "handoff/win-back/r1.jsonl", &fakeReceiptFiles{}, ErrNotReceiptsFile, 0},
		{"open fails", "handoff/win-back/r1.receipts.jsonl", &fakeReceiptFiles{err: errors.New("gone")}, nil, 1},
	}
	for _, c := range cases {
		deps := answerDeps()
		deps.Now = func() time.Time { return fixedNow }
		deps.ReceiptFiles = c.files
		err := NewServer(config.Config{Stage: "dev"}, deps).CaptureReceiptsFile(context.Background(), c.key)
		if c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: err %v", c.name, err)
		}
		if c.files.err != nil && err == nil {
			t.Errorf("%s: want the open error", c.name)
		}
		if len(c.files.keys) != c.opened {
			t.Errorf("%s: opened %v", c.name, c.files.keys)
		}
	}
}
