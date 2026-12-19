package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/smithy-go"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var ErrUnexpectedChallenge = errors.New("unexpected sign-in challenge")

type Authenticator interface {
	InitiateAuth(ctx context.Context, in *cip.InitiateAuthInput, opts ...func(*cip.Options)) (*cip.InitiateAuthOutput, error)
	RespondToAuthChallenge(ctx context.Context, in *cip.RespondToAuthChallengeInput, opts ...func(*cip.Options)) (*cip.RespondToAuthChallengeOutput, error)
}

type Prompter interface {
	ReadLine(label string) (string, error)
	ReadSecret(label string) (string, error)
}

func SignIn(ctx context.Context, auth Authenticator, p Prompter, clientID string) (Tokens, error) {
	email, err := p.ReadLine("Email")
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: read email: %w", err)
	}
	return signInWithEmail(ctx, auth, p, clientID, email)
}

// SignInAt signs in with an email and password, or on a dev stage with its short user and password.
func SignInAt(ctx context.Context, auth Authenticator, doer gen.HttpRequestDoer, p Prompter, endpoint Endpoint) (Tokens, error) {
	name, err := p.ReadLine("Email or dev user")
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: read email: %w", err)
	}
	if !IsShortUser(name) {
		return signInWithEmail(ctx, auth, p, endpoint.ClientID, name)
	}
	password, err := p.ReadSecret("Password")
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: read password: %w", err)
	}
	return SignInShort(ctx, doer, endpoint.APIURL, name, password)
}

func signInWithEmail(ctx context.Context, auth Authenticator, p Prompter, clientID, email string) (Tokens, error) {
	password, err := p.ReadSecret("Password")
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: read password: %w", err)
	}
	out, err := auth.InitiateAuth(ctx, &cip.InitiateAuthInput{
		AuthFlow:       types.AuthFlowTypeUserPasswordAuth,
		ClientId:       aws.String(clientID),
		AuthParameters: map[string]string{"USERNAME": email, "PASSWORD": password},
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: %w", err)
	}
	if out.AuthenticationResult != nil {
		return buildTokens(out.AuthenticationResult, time.Now()), nil
	}
	if out.ChallengeName != types.ChallengeNameTypeNewPasswordRequired {
		return Tokens{}, fmt.Errorf("sign in: %w %q", ErrUnexpectedChallenge, out.ChallengeName)
	}
	return answerNewPassword(ctx, auth, p, clientID, email, out.Session)
}

func answerNewPassword(ctx context.Context, auth Authenticator, p Prompter, clientID, email string, session *string) (Tokens, error) {
	newPassword, err := p.ReadSecret("New password")
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: read new password: %w", err)
	}
	out, err := auth.RespondToAuthChallenge(ctx, &cip.RespondToAuthChallengeInput{
		ChallengeName:      types.ChallengeNameTypeNewPasswordRequired,
		ClientId:           aws.String(clientID),
		Session:            session,
		ChallengeResponses: map[string]string{"USERNAME": email, "NEW_PASSWORD": newPassword},
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("sign in: set new password: %w", err)
	}
	if out.AuthenticationResult == nil {
		return Tokens{}, fmt.Errorf("sign in: %w %q", ErrUnexpectedChallenge, out.ChallengeName)
	}
	return buildTokens(out.AuthenticationResult, time.Now()), nil
}

func buildTokens(result *types.AuthenticationResultType, now time.Time) Tokens {
	return Tokens{
		IDToken:      aws.ToString(result.IdToken),
		RefreshToken: aws.ToString(result.RefreshToken),
		ExpiresAt:    now.Add(time.Duration(result.ExpiresIn) * time.Second).UTC(),
	}
}

func ErrorType(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	if errors.Is(err, ErrUnexpectedChallenge) {
		return "UnexpectedChallenge"
	}
	return "SignInError"
}

func RefreshTokens(ctx context.Context, auth Authenticator, clientID string, t Tokens) (Tokens, error) {
	if t.RefreshToken == "" {
		return Tokens{}, fmt.Errorf("refresh tokens: %w", ErrNoTokens)
	}
	out, err := auth.InitiateAuth(ctx, &cip.InitiateAuthInput{
		AuthFlow:       types.AuthFlowTypeRefreshTokenAuth,
		ClientId:       aws.String(clientID),
		AuthParameters: map[string]string{"REFRESH_TOKEN": t.RefreshToken},
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("refresh tokens: %w", err)
	}
	if out.AuthenticationResult == nil {
		return Tokens{}, fmt.Errorf("refresh tokens: %w", ErrNoTokens)
	}
	fresh := buildTokens(out.AuthenticationResult, time.Now())
	if fresh.RefreshToken == "" {
		fresh.RefreshToken = t.RefreshToken
	}
	return fresh, nil
}
