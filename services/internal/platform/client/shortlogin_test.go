package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
)

type sentLogin struct{ body map[string]string }

func shortServer(t *testing.T, status int, got *sentLogin) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/dev/login" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"idToken":"id-short","refreshToken":"r-short","expiresIn":3600}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestADevUserSignsInThroughTheShortRoute(t *testing.T) {
	var got sentLogin
	srv := shortServer(t, http.StatusOK, &got)
	auth := &fakeAuth{}
	p := &fakePrompter{lines: []string{"admin"}, secrets: []string{"admin"}}
	tokens, err := SignInAt(context.Background(), auth, srv.Client(), p, Endpoint{APIURL: srv.URL + "/", ClientID: "client-1"})
	if err != nil {
		t.Fatal(err)
	}
	if tokens.IDToken != "id-short" || tokens.RefreshToken != "r-short" || tokens.ExpiresAt.Before(time.Now().Add(59*time.Minute)) {
		t.Fatalf("tokens %+v", tokens)
	}
	if got.body["username"] != "admin" || got.body["password"] != "admin" || got.body["client"] != "cli" || auth.initInput != nil {
		t.Fatalf("sent %v, cognito called %v", got.body, auth.initInput != nil)
	}
}

func TestAnEmailStillSignsInWithCognito(t *testing.T) {
	auth := &fakeAuth{initOut: &cip.InitiateAuthOutput{AuthenticationResult: makeAuthResult("id-1")}}
	p := &fakePrompter{lines: []string{"admin@example.com"}, secrets: []string{"Secret-Pass-1!"}}
	tokens, err := SignInAt(context.Background(), auth, http.DefaultClient, p, Endpoint{APIURL: "http://unused.invalid", ClientID: "client-1"})
	if err != nil || tokens.IDToken != "id-1" {
		t.Fatalf("tokens %+v err %v", tokens, err)
	}
}

func TestAWrongShortPairIsNamed(t *testing.T) {
	var got sentLogin
	srv := shortServer(t, http.StatusUnauthorized, &got)
	_, err := SignInShort(context.Background(), srv.Client(), srv.URL, "admin", "nope")
	if !errors.Is(err, ErrWrongPair) {
		t.Fatalf("err %v", err)
	}
}

func TestAnotherShortRouteFailureCarriesItsStatus(t *testing.T) {
	var got sentLogin
	srv := shortServer(t, http.StatusServiceUnavailable, &got)
	_, err := SignInShort(context.Background(), srv.Client(), srv.URL, "admin", "admin")
	if !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err %v", err)
	}
	if _, err := SignInShort(context.Background(), srv.Client(), "http://127.0.0.1:1", "admin", "admin"); err == nil {
		t.Fatal("no error for an unreachable route")
	}
}

func TestOnlyANameWithoutAtIsAShortUser(t *testing.T) {
	for name, want := range map[string]bool{"admin": true, "admin@example.com": false, "": false} {
		if IsShortUser(name) != want {
			t.Fatalf("%q: want %v", name, want)
		}
	}
}
