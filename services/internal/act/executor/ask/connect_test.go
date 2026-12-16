package ask

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func buildConnectDeps() (ConnectDeps, *fakeConfigs, *fakeSecrets, *fakeSender) {
	configs := &fakeConfigs{stored: map[string]store.ExecutorConfig{}}
	secrets := &fakeSecrets{values: map[string][]byte{}}
	sender := &fakeSender{}
	deps := ConnectDeps{
		Programs: fakePrograms{}, Configs: configs, Directory: fakeDirectory{"mia": "sub-mia"}, Secrets: secrets,
		Checker: fakeChecker{}, Sender: sender, Stage: "dev", Now: func() time.Time { return fixedNow },
	}
	return deps, configs, secrets, sender
}

func fullInput() ConnectInput {
	contacts := &store.Contacts{Dataset: "olist_contacts", Key: "order_id", Address: "email"}
	return ConnectInput{
		ProgramID: "review-request",
		Channels: map[string]ChannelInput{
			"email":   {Channel: store.Channel{From: "asks@shop.example", Contacts: contacts, Subject: "s", Body: "b"}},
			"webhook": {Channel: store.Channel{URL: "https://hooks.example/catalog"}, Secret: "s3cret"},
		},
		Approvers: []string{"mia"},
	}
}

func TestConnectAskStoresEnabledChannels(t *testing.T) {
	deps, configs, secrets, sender := buildConnectDeps()
	got, err := ConnectAsk(context.Background(), deps, fullInput())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Channels["email"].Enabled || !got.Channels["webhook"].Enabled || !got.Channels["webhook"].SecretSet {
		t.Fatalf("channels = %+v", got.Channels)
	}
	if diff := cmp.Diff([]string{"sub-mia"}, configs.stored["review-request"].ApproverIDs); diff != "" || !got.UpdatedAt.Equal(fixedNow) {
		t.Fatalf("approver ids (-want +got):\n%s", diff)
	}
	if string(secrets.values["ceap/dev/program/review-request/webhook"]) != "s3cret" {
		t.Fatalf("secrets = %v", secrets.values)
	}
	if len(sender.sent) != 1 || sender.sent[0].body != `{"program":"review-request","type":"ceap.test"}` {
		t.Fatalf("test calls = %+v", sender.sent)
	}
}

func TestConnectAskKeepsTheStoredSecret(t *testing.T) {
	deps, _, secrets, _ := buildConnectDeps()
	if _, err := ConnectAsk(context.Background(), deps, fullInput()); err != nil {
		t.Fatal(err)
	}
	in := fullInput()
	in.Channels["webhook"] = ChannelInput{Channel: store.Channel{URL: "https://hooks.example/catalog"}}
	got, err := ConnectAsk(context.Background(), deps, in)
	if err != nil || !got.Channels["webhook"].Enabled || len(secrets.values) != 1 {
		t.Fatalf("err %v, webhook %+v", err, got.Channels["webhook"])
	}
}

func TestConnectAskDisablesFailingChannels(t *testing.T) {
	cases := []struct {
		name, channel, reason string
		in                    ChannelInput
		change                func(*ConnectDeps, *fakeSender)
	}{
		{"bad from", "email", "from must be an email address", ChannelInput{Channel: store.Channel{From: "asks"}}, nil},
		{"identity", "email", "boom", ChannelInput{Channel: store.Channel{From: "a@b.example"}}, func(d *ConnectDeps, _ *fakeSender) { d.Checker = fakeChecker{emailErr: errBoom} }},
		{"no topic", "sms", "topicArn is required", ChannelInput{}, nil},
		{"topic", "sms", "boom", ChannelInput{Channel: store.Channel{TopicARN: "arn:t"}}, func(d *ConnectDeps, _ *fakeSender) { d.Checker = fakeChecker{topicErr: errBoom} }},
		{"push", "push", ReasonPushMissing, ChannelInput{}, nil},
		{"http url", "webhook", "url must be an https URL", ChannelInput{Channel: store.Channel{URL: "http://hooks.example"}, Secret: "s"}, nil},
		{"no secret", "webhook", "secret is required", ChannelInput{Channel: store.Channel{URL: "https://hooks.example"}}, nil},
		{"status", "webhook", "the test call returned status 404", ChannelInput{Channel: store.Channel{URL: "https://hooks.example"}, Secret: "s"},
			func(_ *ConnectDeps, s *fakeSender) { s.status = []int{404} }},
		{"post", "webhook", "the test call failed: boom", ChannelInput{Channel: store.Channel{URL: "https://hooks.example"}, Secret: "s"},
			func(_ *ConnectDeps, s *fakeSender) { s.errs = []error{errBoom} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, _, _, sender := buildConnectDeps()
			if c.change != nil {
				c.change(&deps, sender)
			}
			in := ConnectInput{ProgramID: "review-request", Channels: map[string]ChannelInput{c.channel: c.in}}
			got, err := ConnectAsk(context.Background(), deps, in)
			if ch := got.Channels[c.channel]; err != nil || ch.Enabled || ch.Reason != c.reason {
				t.Fatalf("err %v, channel %+v", err, ch)
			}
		})
	}
}

func TestConnectAskErrors(t *testing.T) {
	cases := []struct {
		name   string
		change func(*ConnectDeps, *ConnectInput)
		want   error
	}{
		{"program", func(d *ConnectDeps, _ *ConnectInput) { d.Programs = fakePrograms{missing: true} }, program.ErrProgramNotFound},
		{"approver", func(_ *ConnectDeps, in *ConnectInput) { in.Approvers = []string{"bob"} }, ErrUnknownApprover},
		{"directory", func(_ *ConnectDeps, in *ConnectInput) { in.Approvers = []string{"broken"} }, errBoom},
		{"channel name", func(_ *ConnectDeps, in *ConnectInput) { in.Channels["fax"] = ChannelInput{} }, ErrBadConfig},
		{"contact column", func(_ *ConnectDeps, in *ConnectInput) {
			in.Channels["email"] = ChannelInput{Channel: store.Channel{Contacts: &store.Contacts{Key: "order id", Address: "email"}}}
		}, ErrBadConfig},
		{"secret", func(d *ConnectDeps, _ *ConnectInput) { d.Secrets = &fakeSecrets{err: errBoom} }, errBoom},
		{"old config", func(d *ConnectDeps, in *ConnectInput) {
			d.Configs = &fakeConfigs{getErr: errBoom}
			in.Channels["webhook"] = ChannelInput{Channel: store.Channel{URL: "https://hooks.example"}}
		}, errBoom},
		{"store", func(d *ConnectDeps, _ *ConnectInput) {
			d.Configs = &fakeConfigs{stored: map[string]store.ExecutorConfig{}, putErr: errBoom}
		}, errBoom},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, _, _, _ := buildConnectDeps()
			in := fullInput()
			c.change(&deps, &in)
			if _, err := ConnectAsk(context.Background(), deps, in); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
	var field *FieldError
	_, err := ConnectAsk(context.Background(), func() ConnectDeps { d, _, _, _ := buildConnectDeps(); return d }(),
		ConnectInput{ProgramID: "p", Channels: map[string]ChannelInput{"fax": {}}})
	if !errors.As(err, &field) || field.Error() != "ask.channels.fax is not a channel" {
		t.Fatalf("err = %v", err)
	}
}
