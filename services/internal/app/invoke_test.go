package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

type fakeLambda struct {
	in  *lambda.InvokeInput
	out *lambda.InvokeOutput
	err error
}

func (f *fakeLambda) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	f.in = in
	return f.out, f.err
}

var call = SignedCall{Body: []byte(`{"actionId":"a"}`), Signature: "sha256=ab"}

func TestInvokeLambdaWrapsTheSignedBody(t *testing.T) {
	fl := &fakeLambda{out: &lambda.InvokeOutput{Payload: []byte(`{"status":"sent"}`)}}
	got, err := Caller{Lambda: fl}.InvokeApp(context.Background(), Target{Runtime: TargetLambda, Name: "fn"}, call)
	if err != nil || string(got) != `{"status":"sent"}` || aws.ToString(fl.in.FunctionName) != "fn" {
		t.Fatalf("got %s %v", got, err)
	}
	var ev LambdaEvent
	if err := json.Unmarshal(fl.in.Payload, &ev); err != nil || ev.Body != string(call.Body) || ev.Headers[SignatureHeader] != call.Signature {
		t.Fatalf("event %+v %v", ev, err)
	}
}

func TestInvokeLambdaFailuresAreTransient(t *testing.T) {
	for _, fl := range []*fakeLambda{{err: errors.New("throttled")}, {out: &lambda.InvokeOutput{FunctionError: aws.String("Unhandled")}}} {
		_, err := Caller{Lambda: fl}.InvokeApp(context.Background(), Target{Runtime: TargetLambda, Name: "fn"}, call)
		if !errors.Is(err, ErrTransient) {
			t.Fatalf("err %v", err)
		}
	}
}

func TestPostHTTPSSendsTheSignatureHeader(t *testing.T) {
	var seen *http.Request
	var body string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = w.Write([]byte(`{"status":"sent"}`))
	}))
	defer srv.Close()
	got, err := Caller{HTTP: srv.Client()}.InvokeApp(context.Background(), Target{Runtime: TargetHTTPS, Name: srv.URL}, call)
	if err != nil || string(got) != `{"status":"sent"}` || seen.Header.Get(SignatureHeader) != call.Signature || body != string(call.Body) {
		t.Fatalf("got %s %v", got, err)
	}
}

func TestPostHTTPSClassifiesStatuses(t *testing.T) {
	cases := map[int]error{http.StatusBadGateway: ErrTransient, http.StatusForbidden: ErrBadReply}
	for status, want := range cases {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		_, err := Caller{HTTP: srv.Client()}.InvokeApp(context.Background(), Target{Runtime: TargetHTTPS, Name: srv.URL}, call)
		srv.Close()
		if !errors.Is(err, want) {
			t.Errorf("%d: %v", status, err)
		}
	}
}

func TestPostHTTPSRefusesPlainHTTPAndUnknownRuntimes(t *testing.T) {
	inv := Caller{HTTP: http.DefaultClient}
	if _, err := inv.InvokeApp(context.Background(), Target{Runtime: TargetHTTPS, Name: "http://example.com/x"}, call); !errors.Is(err, ErrNotHTTPS) {
		t.Fatalf("err %v", err)
	}
	if _, err := inv.InvokeApp(context.Background(), Target{Runtime: "ftp", Name: "x"}, call); err == nil {
		t.Fatal("unknown runtime accepted")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close()
	_, err := Caller{HTTP: srv.Client()}.InvokeApp(context.Background(), Target{Runtime: TargetHTTPS, Name: srv.URL}, call)
	if !errors.Is(err, ErrTransient) || !strings.Contains(err.Error(), "post") {
		t.Fatalf("err %v", err)
	}
}

func TestInvokeAndPostCarryTheIdempotencyKey(t *testing.T) {
	keyed := SignedCall{Body: call.Body, Signature: call.Signature, Key: "ceap:a:1"}
	fl := &fakeLambda{out: &lambda.InvokeOutput{Payload: []byte(`{"status":"sent"}`)}}
	if _, err := (Caller{Lambda: fl}).InvokeApp(context.Background(), Target{Runtime: TargetLambda, Name: "fn"}, keyed); err != nil {
		t.Fatal(err)
	}
	var ev LambdaEvent
	if err := json.Unmarshal(fl.in.Payload, &ev); err != nil || ev.Headers[KeyHeader] != "ceap:a:1" {
		t.Fatalf("event %+v %v", ev, err)
	}
	var got string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get(KeyHeader)
		w.WriteHeader(http.StatusConflict)
	}))
	defer srv.Close()
	_, err := Caller{HTTP: srv.Client()}.InvokeApp(context.Background(), Target{Runtime: TargetHTTPS, Name: srv.URL}, keyed)
	if got != "ceap:a:1" || !errors.Is(err, ErrTransient) {
		t.Fatalf("header %q err %v", got, err)
	}
}
