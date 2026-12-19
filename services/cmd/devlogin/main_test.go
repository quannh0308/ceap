package main

import (
	"testing"

	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

func TestTheHandlerReadsItsSettingsFromTheEnvironment(t *testing.T) {
	env := map[string]string{"CEAP_LOGIN_SECRET": "ceap/dev/admin-login", "CEAP_USER_POOL_ID": "pool", "CEAP_WEB_CLIENT_ID": "web", "CEAP_CLI_CLIENT_ID": "cli"}
	h := newHandler(&secretsmanager.Client{}, &cip.Client{}, func(k string) string { return env[k] })
	if h.SecretID != "ceap/dev/admin-login" || h.PoolID != "pool" || h.Clients["web"] != "web" || h.Clients["cli"] != "cli" || h.Secrets == nil || h.Auth == nil {
		t.Fatalf("handler %+v", h)
	}
}
