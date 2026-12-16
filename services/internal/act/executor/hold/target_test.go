package hold

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeConfigs struct {
	cfg store.ExecutorConfig
	err error
}

func (f fakeConfigs) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return f.cfg, f.err
}

type fakeSecrets map[string][]byte

func (f fakeSecrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	if v, ok := f[name]; ok {
		return v, nil
	}
	return nil, errors.New("no secret")
}

func TestReadTarget(t *testing.T) {
	hook := store.ExecutorConfig{Channels: map[string]store.Channel{"webhook": {Enabled: true, URL: "https://pay/release"}}}
	secrets := fakeSecrets{"ceap/dev/program/fraud-check/hold": []byte("s")}
	got, err := ReadTarget(context.Background(), fakeConfigs{cfg: hook}, secrets, "dev", "fraud-check")
	if err != nil || got.URL != "https://pay/release" || string(got.Secret) != "s" {
		t.Fatalf("got %+v err %v", got, err)
	}
	tests := []struct {
		name    string
		configs fakeConfigs
		secrets fakeSecrets
	}{
		{"read fails", fakeConfigs{err: errors.New("boom")}, secrets},
		{"no webhook", fakeConfigs{}, secrets},
		{"disabled", fakeConfigs{cfg: store.ExecutorConfig{Channels: map[string]store.Channel{"webhook": {URL: "x"}}}}, secrets},
		{"no secret", fakeConfigs{cfg: hook}, fakeSecrets{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ReadTarget(context.Background(), tt.configs, tt.secrets, "dev", "fraud-check"); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

type fakePrograms struct {
	spec string
	err  error
}

func (f fakePrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	return program.Version{SpecYAML: f.spec}, f.err
}

func TestReadOnTimeout(t *testing.T) {
	spec := "program: fraud-check\nactions: [{ kind: ask }, { kind: hold, on_timeout: release }]\n"
	if got, err := ReadOnTimeout(context.Background(), fakePrograms{spec: spec}, "fraud-check"); err != nil || got != "release" {
		t.Fatalf("got %q err %v", got, err)
	}
	if got, _ := ReadOnTimeout(context.Background(), fakePrograms{spec: "program: x\n"}, "x"); got != "" {
		t.Fatalf("no hold = %q", got)
	}
	if _, err := ReadOnTimeout(context.Background(), fakePrograms{spec: "program: [x"}, "x"); err == nil {
		t.Fatal("want a parse error")
	}
	if _, err := ReadOnTimeout(context.Background(), fakePrograms{err: errors.New("boom")}, "x"); err == nil {
		t.Fatal("want a read error")
	}
}
