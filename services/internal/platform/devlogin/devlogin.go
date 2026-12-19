// Package devlogin signs a person or an agent in to a dev stage with a short user and password: it checks the pair
// against the stage's admin login secret, then signs the admin user in with the real password and returns its tokens.
package devlogin

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

// Secret is the stage's admin login: the real user and password, and the short pair that stands for them.
type Secret struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	ShortUser     string `json:"short_user"`
	ShortPassword string `json:"short_password"`
}

// SecretReader reads the admin login secret.
type SecretReader interface {
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

// Authenticator signs a user in to the user pool.
type Authenticator interface {
	AdminInitiateAuth(ctx context.Context, in *cip.AdminInitiateAuthInput, opts ...func(*cip.Options)) (*cip.AdminInitiateAuthOutput, error)
}

// Tokens are the admin user's Cognito tokens.
type Tokens struct {
	IDToken      string `json:"idToken"`
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	ExpiresIn    int32  `json:"expiresIn"`
}

// Handler answers POST /dev/login. Clients maps the client a caller names, web or cli, to its app client id.
type Handler struct {
	Secrets  SecretReader
	Auth     Authenticator
	SecretID string
	PoolID   string
	Clients  map[string]string
}

// DefaultClient is the client a caller gets when it names none.
const DefaultClient = "web"

type login struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Client   string `json:"client"`
}

var (
	errNotSetUp = errors.New("the dev login is not set up")
	errNoTokens = errors.New("the sign-in returned no tokens")
)

// Handle checks the short pair and returns the admin user's tokens, or 400, 401 or 503.
func (h Handler) Handle(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	in, err := readLogin(req)
	clientID := h.Clients[in.Client]
	if err != nil || clientID == "" {
		return reply(http.StatusBadRequest, map[string]string{"error": "send JSON with username, password and an optional client, web or cli"}), nil
	}
	secret, err := h.readSecret(ctx)
	if err != nil {
		return reply(http.StatusServiceUnavailable, map[string]string{"error": errNotSetUp.Error()}), nil
	}
	if !matchPair(secret, in) {
		return reply(http.StatusUnauthorized, map[string]string{"error": "wrong user or password"}), nil
	}
	tokens, err := h.signIn(ctx, secret, clientID)
	if err != nil {
		return reply(http.StatusBadGateway, map[string]string{"error": err.Error()}), nil
	}
	return reply(http.StatusOK, tokens), nil
}

func readLogin(req events.APIGatewayV2HTTPRequest) (login, error) {
	body := []byte(req.Body)
	if req.IsBase64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(req.Body)
		if err != nil {
			return login{}, err
		}
		body = decoded
	}
	var in login
	if err := json.Unmarshal(body, &in); err != nil {
		return login{}, err
	}
	if in.Client == "" {
		in.Client = DefaultClient
	}
	if in.Username == "" || in.Password == "" {
		return login{}, errors.New("username and password are required")
	}
	return in, nil
}

func (h Handler) readSecret(ctx context.Context) (Secret, error) {
	out, err := h.Secrets.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(h.SecretID)})
	if err != nil {
		return Secret{}, err
	}
	var secret Secret
	if err := json.Unmarshal([]byte(aws.ToString(out.SecretString)), &secret); err != nil {
		return Secret{}, err
	}
	if secret.Username == "" || secret.Password == "" || secret.ShortUser == "" || secret.ShortPassword == "" {
		return Secret{}, errNotSetUp
	}
	return secret, nil
}

func matchPair(secret Secret, in login) bool {
	user := subtle.ConstantTimeCompare([]byte(secret.ShortUser), []byte(in.Username))
	password := subtle.ConstantTimeCompare([]byte(secret.ShortPassword), []byte(in.Password))
	return user&password == 1
}

func (h Handler) signIn(ctx context.Context, secret Secret, clientID string) (Tokens, error) {
	out, err := h.Auth.AdminInitiateAuth(ctx, &cip.AdminInitiateAuthInput{
		AuthFlow:       types.AuthFlowTypeAdminUserPasswordAuth,
		UserPoolId:     aws.String(h.PoolID),
		ClientId:       aws.String(clientID),
		AuthParameters: map[string]string{"USERNAME": secret.Username, "PASSWORD": secret.Password},
	})
	if err != nil {
		return Tokens{}, errors.New("the admin sign-in failed")
	}
	result := out.AuthenticationResult
	if result == nil {
		return Tokens{}, errNoTokens
	}
	return Tokens{
		IDToken:      aws.ToString(result.IdToken),
		AccessToken:  aws.ToString(result.AccessToken),
		RefreshToken: aws.ToString(result.RefreshToken),
		ExpiresIn:    result.ExpiresIn,
	}, nil
}

func reply(status int, body any) events.APIGatewayV2HTTPResponse {
	data, _ := json.Marshal(body)
	return events.APIGatewayV2HTTPResponse{
		StatusCode: status,
		Headers:    map[string]string{"Content-Type": "application/json", "Cache-Control": "no-store"},
		Body:       string(data),
	}
}
