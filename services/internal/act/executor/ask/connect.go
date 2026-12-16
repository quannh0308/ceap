package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	Kind              = "ask"
	WebhookTimeout    = 5 * time.Second
	ReasonPushMissing = "push has no sender yet"
	ReasonNoChannel   = "the channel is not set"
	eventTest         = "ceap.test"
	columnRule        = `^[a-z_][a-z0-9_]{0,63}$`
)

var (
	ErrUnknownApprover = errors.New("unknown_approver")
	ErrUserNotFound    = errors.New("user not found")
	ErrBadConfig       = errors.New("invalid_executor_config")
	columnPattern      = regexp.MustCompile(columnRule)
)

type Directory interface {
	LookupUser(ctx context.Context, username string) (string, error)
}

type Secrets interface {
	PutSecret(ctx context.Context, name string, value []byte) error
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

type Checker interface {
	CheckEmailIdentity(ctx context.Context, identity string) error
	CheckTopic(ctx context.Context, arn string) error
}

type ConfigStore interface {
	PutExecutorConfig(ctx context.Context, c store.ExecutorConfig) error
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type ConnectDeps struct {
	Programs  program.Store
	Configs   ConfigStore
	Directory Directory
	Secrets   Secrets
	Checker   Checker
	Sender    Sender
	Stage     string
	Now       func() time.Time
}

type ChannelInput struct {
	store.Channel
	Secret string
}

type ConnectInput struct {
	ProgramID string
	Channels  map[string]ChannelInput
	Approvers []string
}

type FieldError struct {
	Field, Reason string
}

func (e *FieldError) Error() string { return e.Field + " " + e.Reason }

func (e *FieldError) Unwrap() error { return ErrBadConfig }

func WebhookSecretName(stage, programID string) string {
	return fmt.Sprintf("ceap/%s/program/%s/webhook", stage, programID)
}

func ConnectAsk(ctx context.Context, deps ConnectDeps, in ConnectInput) (store.ExecutorConfig, error) {
	if _, err := deps.Programs.GetLatestProgram(ctx, in.ProgramID); err != nil {
		return store.ExecutorConfig{}, err
	}
	if err := checkInput(in); err != nil {
		return store.ExecutorConfig{}, err
	}
	ids, err := lookupApprovers(ctx, deps.Directory, in.Approvers)
	if err != nil {
		return store.ExecutorConfig{}, err
	}
	cfg := store.ExecutorConfig{
		ProgramID: in.ProgramID, Kind: Kind, Channels: map[string]store.Channel{}, Approvers: in.Approvers,
		ApproverIDs: ids, UpdatedAt: deps.Now().UTC().Truncate(time.Second),
	}
	for _, name := range program.AskChannels {
		c, ok := in.Channels[name]
		if !ok {
			continue
		}
		if cfg.Channels[name], err = connectChannel(ctx, deps, in.ProgramID, name, c); err != nil {
			return store.ExecutorConfig{}, err
		}
	}
	if err := deps.Configs.PutExecutorConfig(ctx, cfg); err != nil {
		return store.ExecutorConfig{}, err
	}
	return cfg, nil
}

func checkInput(in ConnectInput) error {
	for name := range in.Channels {
		if !slices.Contains(program.AskChannels, name) {
			return &FieldError{Field: "ask.channels." + name, Reason: "is not a channel"}
		}
		contacts := in.Channels[name].Contacts
		if contacts == nil {
			continue
		}
		for _, col := range []string{contacts.Key, contacts.Address} {
			if !columnPattern.MatchString(col) {
				return &FieldError{Field: "ask.channels." + name + ".contacts", Reason: "columns must match " + columnRule}
			}
		}
	}
	return nil
}

func lookupApprovers(ctx context.Context, d Directory, names []string) ([]string, error) {
	ids := make([]string, 0, len(names))
	for _, name := range names {
		id, err := d.LookupUser(ctx, name)
		if errors.Is(err, ErrUserNotFound) {
			return nil, fmt.Errorf("approver %q: %w", name, ErrUnknownApprover)
		}
		if err != nil {
			return nil, fmt.Errorf("look up approver %q: %w", name, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func connectChannel(ctx context.Context, deps ConnectDeps, programID, name string, in ChannelInput) (store.Channel, error) {
	c := in.Channel
	c.Enabled, c.Reason = false, ""
	if name == "webhook" {
		if err := storeWebhookSecret(ctx, deps, programID, &c, in.Secret); err != nil {
			return store.Channel{}, err
		}
	}
	if err := testChannel(ctx, deps, programID, name, c); err != nil {
		c.Reason = err.Error()
		return c, nil
	}
	c.Enabled = true
	return c, nil
}

func storeWebhookSecret(ctx context.Context, deps ConnectDeps, programID string, c *store.Channel, secret string) error {
	if secret != "" {
		if err := deps.Secrets.PutSecret(ctx, WebhookSecretName(deps.Stage, programID), []byte(secret)); err != nil {
			return err
		}
		c.SecretSet = true
		return nil
	}
	old, err := deps.Configs.GetExecutorConfig(ctx, programID, Kind)
	if err != nil && !errors.Is(err, store.ErrExecutorNotConnected) {
		return err
	}
	c.SecretSet = old.Channels["webhook"].SecretSet
	return nil
}

func testChannel(ctx context.Context, deps ConnectDeps, programID, name string, c store.Channel) error {
	switch name {
	case "email":
		return testEmail(ctx, deps.Checker, c.From)
	case "sms":
		if c.TopicARN == "" {
			return errors.New("topicArn is required")
		}
		return deps.Checker.CheckTopic(ctx, c.TopicARN)
	case "webhook":
		return testWebhook(ctx, deps, programID, c)
	}
	return errors.New(ReasonPushMissing)
}

func testEmail(ctx context.Context, checker Checker, from string) error {
	at := strings.LastIndex(from, "@")
	if at <= 0 || at == len(from)-1 {
		return errors.New("from must be an email address")
	}
	return checker.CheckEmailIdentity(ctx, from[at+1:])
}

func testWebhook(ctx context.Context, deps ConnectDeps, programID string, c store.Channel) error {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("url must be an https URL")
	}
	if !c.SecretSet {
		return errors.New("secret is required")
	}
	secret, err := deps.Secrets.GetSecret(ctx, WebhookSecretName(deps.Stage, programID))
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"type": eventTest, "program": programID})
	if err != nil {
		return fmt.Errorf("encode the test call: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, WebhookTimeout)
	defer cancel()
	status, err := deps.Sender.PostWebhook(ctx, c.URL, secret, body)
	if err != nil {
		return fmt.Errorf("the test call failed: %w", err)
	}
	if status < 200 || status > 299 {
		return fmt.Errorf("the test call returned status %d", status)
	}
	return nil
}
