package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/need"
	"github.com/quannh0308/ceap/services/internal/result"
)

type fakeOwners struct {
	owner need.Owner
	err   error
}

func (f *fakeOwners) GetOwner(context.Context, string) (need.Owner, error) {
	if f.owner.Channel == "" {
		return need.Owner{Channel: need.ChannelCopy}, f.err
	}
	return f.owner, f.err
}

func (f *fakeOwners) PutOwner(_ context.Context, _ string, o need.Owner) error {
	f.owner = o
	return f.err
}

type fakeOwnerSecrets map[string][]byte

func (f fakeOwnerSecrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	v, ok := f[name]
	if !ok {
		return nil, errors.New("no secret")
	}
	return v, nil
}

func (f fakeOwnerSecrets) PutSecret(_ context.Context, name string, value []byte) error {
	f[name] = value
	return nil
}

type fakeOwnerHook struct {
	code   int
	url    string
	secret []byte
	body   []byte
}

func (f *fakeOwnerHook) PostWebhook(_ context.Context, url string, secret, body []byte) (int, error) {
	f.url, f.secret, f.body = url, secret, body
	return f.code, nil
}

type fakeRequestFiles map[string][]byte

func (f fakeRequestFiles) PutNew(_ context.Context, key, _ string, body []byte) (bool, error) {
	if _, ok := f[key]; ok {
		return false, nil
	}
	f[key] = body
	return true, nil
}

func buildSenderDeps(t *testing.T) (Deps, *fakeNeeds, *fakeOwnerHook, fakeRequestFiles) {
	t.Helper()
	deps, store := buildNeedDeps(t)
	hook, files := &fakeOwnerHook{code: http.StatusNoContent}, fakeRequestFiles{}
	deps.Sender = NeedSender{Owners: &fakeOwners{}, Secrets: fakeOwnerSecrets{}, Webhook: hook, Files: files}
	deps.Results.Key = answerKey
	return deps, store, hook, files
}

func signAnswer(t *testing.T, runID, actionID string) string {
	t.Helper()
	return result.SignToken(answerKey, runID, actionID, time.Now().Add(time.Hour))
}

func readRequestRow(t *testing.T, body []byte) need.RequestRow {
	t.Helper()
	var row need.RequestRow
	line, err := bufio.NewReader(bytes.NewReader(body)).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(line, &row); err != nil {
		t.Fatal(err)
	}
	return row
}

func TestSetDataOwner(t *testing.T) {
	deps, _, _, _ := buildSenderDeps(t)
	code, body := serve(t, deps, http.MethodPut, "/datasets/online_retail/owner", `{"channel":"webhook","url":"https://hooks.example.com/d","secret":"s3"}`)
	if code != http.StatusOK || body["signed"] != true || body["url"] != "https://hooks.example.com/d" {
		t.Fatalf("%d %v", code, body)
	}
	if _, ok := body["secret"]; ok {
		t.Fatal("the secret is returned")
	}
	if got := deps.Sender.Secrets.(fakeOwnerSecrets)["ceap/dev/dataset/online_retail/owner"]; string(got) != "s3" {
		t.Fatalf("secret %q", got)
	}
	for _, bad := range []string{`{"channel":"webhook","url":"http://x"}`, `{"channel":"fax"}`} {
		if code, _ := serve(t, deps, http.MethodPut, "/datasets/online_retail/owner", bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	deps.IsAppApprover = func(context.Context) bool { return false }
	if code, _ := serve(t, deps, http.MethodPut, "/datasets/online_retail/owner", `{"channel":"copy"}`); code != http.StatusForbidden {
		t.Errorf("not an approver: %d", code)
	}
}

func TestAskTheOwnerByHandOffThenOwnerAccepts(t *testing.T) {
	deps, store, _, files := buildSenderDeps(t)
	deps.Sender.Owners = &fakeOwners{owner: need.Owner{Channel: need.ChannelHandOff}}
	code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	req := body["request"].(map[string]any)
	if code != http.StatusOK || req["channel"] != "hand_off" || req["file"] != "handoff/needs/online_retail/template-contact.jsonl" {
		t.Fatalf("%d %v", code, body)
	}
	row := readRequestRow(t, files["handoff/needs/online_retail/template-contact.jsonl"])
	if row.NeedID != "template:contact" || row.Text == "" || row.Link != "/data/online_retail" {
		t.Fatalf("row %+v", row)
	}
	code, body = serve(t, deps, http.MethodPost, "/results", `{"token":"`+row.ReceiptToken+`","kind":"data_request","answer":"accepted"}`)
	if code != http.StatusCreated || body["actionId"] != "template:contact" {
		t.Fatalf("%d %v", code, body)
	}
	last := store.requests[len(store.requests)-1]
	if last.Status != need.RequestAccepted || last.Channel != need.ChannelHandOff || last.UpdatedBy != "owner" {
		t.Fatalf("request %+v", last)
	}
	code, _ = serve(t, deps, http.MethodPost, "/results", `{"token":"`+row.ReceiptToken+`","kind":"data_request","answer":"delivered"}`)
	if code != http.StatusBadRequest {
		t.Errorf("owner sets delivered: %d", code)
	}
}

func TestAskTheOwnerByWebhook(t *testing.T) {
	deps, _, hook, _ := buildSenderDeps(t)
	deps.Sender.Secrets.(fakeOwnerSecrets)["s"] = []byte("k")
	deps.Sender.Owners = &fakeOwners{owner: need.Owner{Channel: need.ChannelWebhook, URL: "https://hooks.example.com/d", SecretName: "s"}}
	code, body := serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/measured:customer_id/request", `{}`)
	if code != http.StatusOK || body["request"].(map[string]any)["channel"] != "webhook" {
		t.Fatalf("%d %v", code, body)
	}
	if hook.url != "https://hooks.example.com/d" || string(hook.secret) != "k" || readRequestRow(t, hook.body).ReceiptToken == "" {
		t.Fatalf("hook %+v", hook)
	}
	hook.code = http.StatusInternalServerError
	code, body = serve(t, deps, http.MethodPost, "/datasets/online_retail/needs/template:contact/request", `{}`)
	if code != http.StatusBadGateway || body["code"] != "owner_unreachable" {
		t.Fatalf("%d %v", code, body)
	}
}

func TestDataRequestResultRejectsOtherTokens(t *testing.T) {
	deps, _, _, _ := buildSenderDeps(t)
	run := signAnswer(t, "run-1", "a-1")
	code, _ := serve(t, deps, http.MethodPost, "/results", `{"token":"`+run+`","kind":"data_request","answer":"accepted"}`)
	if code != http.StatusUnauthorized {
		t.Errorf("run token: %d", code)
	}
	code, _ = serve(t, deps, http.MethodPost, "/results", `{"token":"x.y","kind":"data_request","answer":"accepted"}`)
	if code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", code)
	}
	needToken := signAnswer(t, need.TokenRun("online_retail"), "template:contact")
	code, _ = serve(t, deps, http.MethodPost, "/results", `{"token":"`+needToken+`","kind":"data_request","answer":"accepted"}`)
	if code != http.StatusBadRequest {
		t.Errorf("no request yet: %d", code)
	}
	deps.Needs = nil
	if code, _ := serve(t, deps, http.MethodPost, "/results", `{"token":"`+needToken+`","kind":"data_request","answer":"accepted"}`); code < 500 {
		t.Errorf("no store: %d", code)
	}
}
