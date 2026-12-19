package devlogin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

type fakeSecrets struct {
	value string
	err   error
}

func (f fakeSecrets) GetSecretValue(_ context.Context, _ *secretsmanager.GetSecretValueInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String(f.value)}, f.err
}

type fakeAuth struct {
	got    *cip.AdminInitiateAuthInput
	result *types.AuthenticationResultType
	err    error
}

func (f *fakeAuth) AdminInitiateAuth(_ context.Context, in *cip.AdminInitiateAuthInput, _ ...func(*cip.Options)) (*cip.AdminInitiateAuthOutput, error) {
	f.got = in
	return &cip.AdminInitiateAuthOutput{AuthenticationResult: f.result}, f.err
}

const fullSecret = `{"username":"admin@example.com","password":"Real-Pass-123!","short_user":"admin","short_password":"admin"}`

func newHandler(secret string, auth *fakeAuth) Handler {
	return Handler{Secrets: fakeSecrets{value: secret}, Auth: auth, SecretID: "ceap/dev/admin-login", PoolID: "pool", Clients: map[string]string{"web": "web-id", "cli": "cli-id"}}
}

func post(body string) events.APIGatewayV2HTTPRequest {
	return events.APIGatewayV2HTTPRequest{Body: body}
}

func signedIn() *fakeAuth {
	return &fakeAuth{result: &types.AuthenticationResultType{IdToken: aws.String("id"), AccessToken: aws.String("access"), RefreshToken: aws.String("refresh"), ExpiresIn: 3600}}
}

func TestTheShortPairSignsInTheAdminUserWithTheRealPassword(t *testing.T) {
	auth := signedIn()
	res, err := newHandler(fullSecret, auth).Handle(context.Background(), post(`{"username":"admin","password":"admin"}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("status %d err %v body %s", res.StatusCode, err, res.Body)
	}
	var tokens Tokens
	if err := json.Unmarshal([]byte(res.Body), &tokens); err != nil || tokens.IDToken != "id" || tokens.RefreshToken != "refresh" || tokens.ExpiresIn != 3600 {
		t.Fatalf("tokens %+v err %v", tokens, err)
	}
	params := auth.got.AuthParameters
	if params["USERNAME"] != "admin@example.com" || params["PASSWORD"] != "Real-Pass-123!" || aws.ToString(auth.got.ClientId) != "web-id" || auth.got.AuthFlow != types.AuthFlowTypeAdminUserPasswordAuth {
		t.Fatalf("auth input %+v", auth.got)
	}
	if res.Headers["Cache-Control"] != "no-store" {
		t.Fatalf("headers %v", res.Headers)
	}
}

func TestTheCliClientGetsItsOwnTokens(t *testing.T) {
	auth := signedIn()
	res, _ := newHandler(fullSecret, auth).Handle(context.Background(), post(`{"username":"admin","password":"admin","client":"cli"}`))
	if res.StatusCode != http.StatusOK || aws.ToString(auth.got.ClientId) != "cli-id" {
		t.Fatalf("status %d client %v", res.StatusCode, auth.got)
	}
}

func TestABase64BodyIsRead(t *testing.T) {
	req := events.APIGatewayV2HTTPRequest{Body: base64.StdEncoding.EncodeToString([]byte(`{"username":"admin","password":"admin"}`)), IsBase64Encoded: true}
	res, _ := newHandler(fullSecret, signedIn()).Handle(context.Background(), req)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
}

func TestAWrongPairIsRefusedWithoutASignIn(t *testing.T) {
	for _, body := range []string{`{"username":"admin","password":"nope"}`, `{"username":"root","password":"admin"}`, `{"username":"admin@example.com","password":"Real-Pass-123!"}`} {
		auth := signedIn()
		res, _ := newHandler(fullSecret, auth).Handle(context.Background(), post(body))
		if res.StatusCode != http.StatusUnauthorized || auth.got != nil {
			t.Fatalf("body %s: status %d signed in %v", body, res.StatusCode, auth.got != nil)
		}
	}
}

func TestABadBodyIsA400(t *testing.T) {
	for _, req := range []events.APIGatewayV2HTTPRequest{post(`not json`), post(`{"username":"admin"}`), post(`{"username":"admin","password":"admin","client":"other"}`), {Body: "%%", IsBase64Encoded: true}} {
		res, _ := newHandler(fullSecret, signedIn()).Handle(context.Background(), req)
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("body %q: status %d", req.Body, res.StatusCode)
		}
	}
}

func TestASecretWithoutTheShortPairRefusesEveryLogin(t *testing.T) {
	cases := []Handler{
		newHandler(`{"username":"admin@example.com","password":"Real-Pass-123!"}`, signedIn()),
		newHandler(`not json`, signedIn()),
		{Secrets: fakeSecrets{err: errors.New("denied")}, Auth: signedIn(), Clients: map[string]string{"web": "web-id"}},
	}
	for i, h := range cases {
		res, _ := h.Handle(context.Background(), post(`{"username":"admin","password":"admin"}`))
		if res.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("case %d: status %d", i, res.StatusCode)
		}
	}
}

func TestAFailedAdminSignInIsA502(t *testing.T) {
	for _, auth := range []*fakeAuth{{err: errors.New("NotAuthorizedException")}, {}} {
		res, _ := newHandler(fullSecret, auth).Handle(context.Background(), post(`{"username":"admin","password":"admin"}`))
		if res.StatusCode != http.StatusBadGateway {
			t.Fatalf("status %d body %s", res.StatusCode, res.Body)
		}
	}
}
