package client

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/smithy-go"
)

func TestSignInWithPassword(t *testing.T) {
	auth := &fakeAuth{initOut: &cip.InitiateAuthOutput{AuthenticationResult: makeAuthResult("id-1")}}
	p := &fakePrompter{lines: []string{"admin@example.com"}, secrets: []string{"Secret-Pass-1!"}}
	before := time.Now()
	got, err := SignIn(context.Background(), auth, p, "client-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.IDToken != "id-1" || got.RefreshToken != "refresh-id-1" {
		t.Fatalf("tokens = %+v", got)
	}
	if got.ExpiresAt.Before(before.Add(time.Hour)) || got.ExpiresAt.After(time.Now().Add(time.Hour)) {
		t.Fatalf("expiresAt = %v, want about one hour from now", got.ExpiresAt)
	}
	if auth.initInput.AuthFlow != types.AuthFlowTypeUserPasswordAuth || aws.ToString(auth.initInput.ClientId) != "client-1" {
		t.Fatalf("initiate input = %+v", auth.initInput)
	}
	if auth.initInput.AuthParameters["USERNAME"] != "admin@example.com" {
		t.Fatalf("username = %q", auth.initInput.AuthParameters["USERNAME"])
	}
}

func TestSignInAnswersTheNewPasswordChallenge(t *testing.T) {
	auth := &fakeAuth{
		initOut: &cip.InitiateAuthOutput{
			ChallengeName: types.ChallengeNameTypeNewPasswordRequired,
			Session:       aws.String("session-1"),
		},
		respondOut: &cip.RespondToAuthChallengeOutput{AuthenticationResult: makeAuthResult("id-2")},
	}
	p := &fakePrompter{lines: []string{"admin@example.com"}, secrets: []string{"Temp-Pass-1!", "New-Pass-12345!"}}
	got, err := SignIn(context.Background(), auth, p, "client-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.IDToken != "id-2" {
		t.Fatalf("idToken = %q, want id-2", got.IDToken)
	}
	in := auth.respondInput
	if aws.ToString(in.Session) != "session-1" || in.ChallengeResponses["NEW_PASSWORD"] != "New-Pass-12345!" {
		t.Fatalf("respond input = %+v", in)
	}
	if strings.Join(p.labels, ",") != "Email,Password,New password" {
		t.Fatalf("prompts = %v", p.labels)
	}
}

func TestSignInWrongPasswordReportsTheCognitoErrorType(t *testing.T) {
	cognitoErr := &smithy.GenericAPIError{Code: "NotAuthorizedException", Message: "Incorrect username or password."}
	auth := &fakeAuth{initErr: cognitoErr}
	p := &fakePrompter{lines: []string{"admin@example.com"}, secrets: []string{"Wrong-Pass-1!"}}
	_, err := SignIn(context.Background(), auth, p, "client-1")
	if err == nil {
		t.Fatal("want an error")
	}
	if got := ErrorType(err); got != "NotAuthorizedException" {
		t.Fatalf("ErrorType = %q", got)
	}
	if strings.Contains(err.Error(), "Wrong-Pass-1!") {
		t.Fatal("error leaks the password")
	}
}

func TestSignInFailures(t *testing.T) {
	newPassword := &cip.InitiateAuthOutput{ChallengeName: types.ChallengeNameTypeNewPasswordRequired}
	tests := []struct {
		name     string
		auth     *fakeAuth
		prompter *fakePrompter
		wantType string
	}{
		{"no email", &fakeAuth{}, &fakePrompter{}, "SignInError"},
		{"no password", &fakeAuth{}, &fakePrompter{lines: []string{"a@example.com"}}, "SignInError"},
		{"other challenge", &fakeAuth{initOut: &cip.InitiateAuthOutput{ChallengeName: types.ChallengeNameTypeSmsMfa}}, newSignInPrompter(), "UnexpectedChallenge"},
		{"no new password", &fakeAuth{initOut: newPassword}, newSignInPrompter(), "SignInError"},
		{"challenge rejected", &fakeAuth{initOut: newPassword, respondErr: &smithy.GenericAPIError{Code: "InvalidPasswordException"}}, newSignInPrompter("short"), "InvalidPasswordException"},
		{"challenge without result", &fakeAuth{initOut: newPassword, respondOut: &cip.RespondToAuthChallengeOutput{}}, newSignInPrompter("New-Pass-12345!"), "UnexpectedChallenge"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := SignIn(context.Background(), tt.auth, tt.prompter, "client-1")
			if err == nil {
				t.Fatal("want an error")
			}
			if got := ErrorType(err); got != tt.wantType {
				t.Fatalf("ErrorType = %q, want %q (%v)", got, tt.wantType, err)
			}
		})
	}
}

func newSignInPrompter(extraSecrets ...string) *fakePrompter {
	return &fakePrompter{lines: []string{"a@example.com"}, secrets: append([]string{"Temp-Pass-1!"}, extraSecrets...)}
}

func TestErrorTypeOfPlainError(t *testing.T) {
	if got := ErrorType(errors.New("boom")); got != "SignInError" {
		t.Fatalf("ErrorType = %q", got)
	}
}

func TestRefreshTokensKeepsTheRefreshToken(t *testing.T) {
	ctx := context.Background()
	result := makeAuthResult("id-2")
	result.RefreshToken = nil
	auth := &fakeAuth{initOut: &cip.InitiateAuthOutput{AuthenticationResult: result}}
	fresh, err := RefreshTokens(ctx, auth, "client", Tokens{IDToken: "id-1", RefreshToken: "r1"})
	if err != nil || fresh.IDToken != "id-2" || fresh.RefreshToken != "r1" || fresh.ExpiresAt.IsZero() {
		t.Fatalf("fresh = %+v %v", fresh, err)
	}
	if auth.initInput.AuthFlow != types.AuthFlowTypeRefreshTokenAuth || auth.initInput.AuthParameters["REFRESH_TOKEN"] != "r1" {
		t.Fatalf("input = %+v", auth.initInput)
	}
	if _, err := RefreshTokens(ctx, auth, "client", Tokens{}); !errors.Is(err, ErrNoTokens) {
		t.Fatalf("no refresh token: %v", err)
	}
	if _, err := RefreshTokens(ctx, &fakeAuth{initOut: &cip.InitiateAuthOutput{}}, "client", Tokens{RefreshToken: "r1"}); !errors.Is(err, ErrNoTokens) {
		t.Fatalf("no result: %v", err)
	}
	if _, err := RefreshTokens(ctx, &fakeAuth{initErr: errors.New("expired")}, "client", Tokens{RefreshToken: "r1"}); err == nil {
		t.Fatal("expected an error")
	}
}
