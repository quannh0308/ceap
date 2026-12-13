package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

type scriptedInvoker struct {
	replies []scriptedReply
	calls   []SignedCall
}

type scriptedReply struct {
	body string
	err  error
	hang bool
}

func (s *scriptedInvoker) InvokeApp(ctx context.Context, _ Target, call SignedCall) ([]byte, error) {
	s.calls = append(s.calls, call)
	r := s.replies[min(len(s.calls), len(s.replies))-1]
	if r.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return []byte(r.body), r.err
}

func noSleep(context.Context, time.Duration) error { return nil }

func dispatcher(inv Invoker) Dispatcher {
	return Dispatcher{Invoker: inv, Target: Target{Runtime: TargetLambda, Name: "ceap-dev-app-slack-ask"}, Key: []byte("k"), Sleep: noSleep}
}

var askRequest = ChannelRequest{ActionID: "a-1", Kind: "ask", Gap: map[string]any{"subject": "s-1"}, Config: map[string]string{"channel": "#c"}}

func TestSignBodyIsVerifiedAndTamperFails(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		key := rapid.SliceOfN(rapid.Byte(), 1, 64).Draw(t, "key")
		body := rapid.SliceOfN(rapid.Byte(), 1, 256).Draw(t, "body")
		sig := SignBody(key, body)
		if !strings.HasPrefix(sig, "sha256=") || !VerifySignature(key, body, sig) {
			t.Fatalf("signature %s does not verify", sig)
		}
		i := rapid.IntRange(0, len(body)-1).Draw(t, "i")
		changed := append([]byte(nil), body...)
		changed[i] ^= byte(rapid.IntRange(1, 255).Draw(t, "flip"))
		if VerifySignature(key, changed, sig) {
			t.Fatalf("changed byte %d still verifies", i)
		}
	})
}

func TestParseChannelRef(t *testing.T) {
	cases := []struct {
		ref, id, name string
		ok            bool
	}{
		{"app:slack-ask/slack", "slack-ask", "slack", true},
		{"app:github-route/issue", "github-route", "issue", true},
		{"app:slack-ask", "", "", false},
		{"email", "", "", false},
		{"app:Slack/slack", "", "", false},
		{"app:slack-ask/slack/x", "", "", false},
	}
	for _, c := range cases {
		id, name, ok := ParseChannelRef(c.ref)
		if id != c.id || name != c.name || ok != c.ok {
			t.Errorf("%s: got %s %s %v", c.ref, id, name, ok)
		}
	}
	if !IsChannelRef("app:x") || IsChannelRef("app:") || IsChannelRef("email") {
		t.Fatal("IsChannelRef")
	}
}

func TestDispatchActionSignsTheContractBody(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{body: `{"status":"sent","result":{"ts":"1"}}`}}}
	reply, err := DispatchAction(context.Background(), dispatcher(inv), askRequest)
	if err != nil || reply.Status != StatusSent || string(reply.Result) != `{"ts":"1"}` {
		t.Fatalf("got %+v %v", reply, err)
	}
	call := inv.calls[0]
	var sent map[string]any
	if err := json.Unmarshal(call.Body, &sent); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"actionId", "kind", "gap", "config"} {
		if _, ok := sent[k]; !ok {
			t.Fatalf("body misses %s: %s", k, call.Body)
		}
	}
	if sent["contract"] != float64(Contract) || !VerifySignature([]byte("k"), call.Body, call.Signature) {
		t.Fatalf("body %s signature %s", call.Body, call.Signature)
	}
}

func TestDispatchActionRetriesTransientFailuresWithTheSameBody(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{err: ErrTransient}, {hang: true}, {body: `{"status":"filled"}`}}}
	d := dispatcher(inv)
	d.Timeout = 10 * time.Millisecond
	var waits []time.Duration
	d.Sleep = func(_ context.Context, w time.Duration) error { waits = append(waits, w); return nil }
	reply, err := DispatchAction(context.Background(), d, askRequest)
	if err != nil || reply.Status != StatusFilled || string(reply.Result) != "{}" {
		t.Fatalf("got %+v %v", reply, err)
	}
	if len(inv.calls) != 3 || len(waits) != 2 || waits[1] <= waits[0] {
		t.Fatalf("calls %d waits %v", len(inv.calls), waits)
	}
	if !bytes.Equal(inv.calls[0].Body, inv.calls[2].Body) {
		t.Fatal("a retry changed the body")
	}
}

func TestDispatchActionGivesUpAfterFourCalls(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{err: ErrTransient}}}
	_, err := DispatchAction(context.Background(), dispatcher(inv), askRequest)
	if !errors.Is(err, ErrGaveUp) || len(inv.calls) != MaxRetries+1 {
		t.Fatalf("calls %d err %v", len(inv.calls), err)
	}
}

func TestDispatchActionStopsWhenTheWaitIsCancelled(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{err: ErrTransient}}}
	d := dispatcher(inv)
	d.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err := DispatchAction(context.Background(), d, askRequest); !errors.Is(err, context.Canceled) || len(inv.calls) != 1 {
		t.Fatalf("calls %d err %v", len(inv.calls), err)
	}
}

func TestDispatchActionRejectsRepliesOutsideTheContract(t *testing.T) {
	cases := map[string]scriptedReply{
		"not json":       {body: "ok"},
		"unknown status": {body: `{"status":"done"}`},
		"future version": {body: `{"contract":9,"status":"sent"}`},
		"too large":      {body: `{"status":"sent","result":{"x":"` + strings.Repeat("a", MaxReplyBytes) + `"}}`},
		"hard error":     {err: errors.New("denied")},
	}
	for name, r := range cases {
		inv := &scriptedInvoker{replies: []scriptedReply{r}}
		_, err := DispatchAction(context.Background(), dispatcher(inv), askRequest)
		if err == nil || errors.Is(err, ErrGaveUp) || len(inv.calls) != 1 {
			t.Errorf("%s: calls %d err %v", name, len(inv.calls), err)
		}
	}
}

func TestAcceptsContract(t *testing.T) {
	if !AcceptsContract(0) || !AcceptsContract(Contract) || AcceptsContract(Contract+1) {
		t.Fatal("contract versions")
	}
}

func TestIdempotencyKeyNamesTheActionAndGroup(t *testing.T) {
	cases := []struct {
		group int
		want  string
	}{{0, "ceap:a-1:1"}, {1, "ceap:a-1:1"}, {3, "ceap:a-1:3"}}
	for _, c := range cases {
		if got := IdempotencyKey("a-1", c.group); got != c.want {
			t.Errorf("group %d: %s", c.group, got)
		}
	}
}

func TestDispatchActionSendsTheSameKeyOnEveryRetry(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{err: ErrTransient}, {body: `{"status":"in_progress"}`}, {body: `{"status":"sent"}`}}}
	req := askRequest
	req.IdempotencyKey = IdempotencyKey(req.ActionID, 1)
	reply, err := DispatchAction(context.Background(), dispatcher(inv), req)
	if err != nil || reply.Status != StatusSent || len(inv.calls) != 3 {
		t.Fatalf("reply %+v calls %d err %v", reply, len(inv.calls), err)
	}
	for _, c := range inv.calls {
		var sent ChannelRequest
		if err := json.Unmarshal(c.Body, &sent); err != nil || c.Key != "ceap:a-1:1" || sent.IdempotencyKey != c.Key {
			t.Fatalf("call key %q body key %q %v", c.Key, sent.IdempotencyKey, err)
		}
	}
}

func TestDispatchActionGivesUpWhenTheKeyStaysInProgress(t *testing.T) {
	inv := &scriptedInvoker{replies: []scriptedReply{{body: `{"status":"in_progress"}`}}}
	_, err := DispatchAction(context.Background(), dispatcher(inv), askRequest)
	if !errors.Is(err, ErrGaveUp) || len(inv.calls) != MaxRetries+1 {
		t.Fatalf("calls %d err %v", len(inv.calls), err)
	}
}
