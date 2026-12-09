package client

import (
	"context"
	"errors"
	"testing"
)

func TestResolveEndpoint(t *testing.T) {
	cf := &fakeStacks{outputs: map[string]map[string]string{
		"ceap-dev-control":    {"ApiUrl": "https://api.example.com"},
		"ceap-dev-foundation": {"UserPoolClientId": "client-1", "UserPoolId": "pool"},
	}}
	got, err := ResolveEndpoint(context.Background(), cf, "dev")
	if err != nil {
		t.Fatal(err)
	}
	if got != (Endpoint{APIURL: "https://api.example.com", ClientID: "client-1"}) {
		t.Fatalf("endpoint = %+v", got)
	}
}

func TestResolveEndpointFailures(t *testing.T) {
	errDescribe := errors.New("stack not found")
	tests := []struct {
		name string
		cf   *fakeStacks
		want error
	}{
		{"describe fails", &fakeStacks{err: errDescribe}, errDescribe},
		{"no api url", &fakeStacks{outputs: map[string]map[string]string{}}, ErrMissingOutput},
		{"no client id", &fakeStacks{outputs: map[string]map[string]string{
			"ceap-dev-control": {"ApiUrl": "https://api.example.com"},
		}}, ErrMissingOutput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ResolveEndpoint(context.Background(), tt.cf, "dev")
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}
