package ask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	SendRetries         = 3
	ReasonNoContact     = "no_contact"
	ReasonDisabled      = "channel_disabled"
	ChannelReplay       = "replay"
	EventActionExecuted = "ActionExecuted"
	eventAsk            = "ceap.ask"
	defaultSubject      = "A quick question about {{.Subject}}"
	defaultBody         = "Hello,\n\nCould you tell us the {{.Field}} for {{.Subject}}?\nAnswer here: {{.AnswerURL}}\n\nTo get no more questions: {{.OptOutURL}}\n"
	defaultSMS          = "{{.Field}} for {{.Subject}}? Answer: {{.AnswerURL}} Stop: {{.OptOutURL}}"
	firstBackoff        = time.Second
)

var errClientStatus = errors.New("the webhook refused the ask")

type ActionStore interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type ContactReader interface {
	ReadAddresses(ctx context.Context, run store.Run, c store.Contacts) (map[string]string, error)
}

type RecordSink interface {
	PutActionRecords(ctx context.Context, records []chooser.ActionRecord) error
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type AnswerLinks struct {
	AnswerURL, OptOutURL string
}

type Deps struct {
	Sender   Sender
	Actions  ActionStore
	Contacts ContactReader
	Records  RecordSink
	Events   Publisher
	Secrets  Secrets
	Links    func(a store.Action) (AnswerLinks, error)
	Sleep    func(ctx context.Context, d time.Duration) error
	Jitter   func(d time.Duration) time.Duration
	Now      func() time.Time
	Stage    string
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
}

type message struct {
	Subject, Field, Program, AnswerURL, OptOutURL string
}

type channelPlan struct {
	store.Channel
	subject, body *template.Template
	addresses     map[string]string
	secret        []byte
}

type outbox struct {
	deps     Deps
	run      store.Run
	channels map[string]*channelPlan
	replay   bool
}

func ExecuteAsks(ctx context.Context, deps Deps, run store.Run, cfg store.ExecutorConfig) (Summary, error) {
	summary := Summary{RunID: run.RunID, Kind: Kind}
	all, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return summary, err
	}
	var allowed []store.Action
	for i := range all {
		if all[i].Kind == Kind && all[i].Status == store.StatusAllowed {
			allowed = append(allowed, all[i])
		}
	}
	if len(allowed) == 0 {
		return summary, nil
	}
	box, err := planOutbox(ctx, deps, run, cfg, allowed)
	if err != nil {
		return summary, err
	}
	done, err := box.sendAll(ctx, allowed, &summary)
	if err != nil {
		return summary, err
	}
	return summary, box.recordAll(ctx, done)
}

func planOutbox(ctx context.Context, deps Deps, run store.Run, cfg store.ExecutorConfig, allowed []store.Action) (*outbox, error) {
	box := &outbox{deps: deps, run: run, channels: map[string]*channelPlan{}, replay: cfg.Replay.Enabled}
	for i := range allowed {
		if box.replay {
			break
		}
		name := allowed[i].Channel
		if _, ok := box.channels[name]; ok {
			continue
		}
		plan, err := planChannel(ctx, deps, run, name, cfg.Channels[name])
		if err != nil {
			return nil, err
		}
		box.channels[name] = plan
	}
	return box, nil
}

func planChannel(ctx context.Context, deps Deps, run store.Run, name string, c store.Channel) (*channelPlan, error) {
	plan := &channelPlan{Channel: c, addresses: map[string]string{}}
	if !c.Enabled {
		return plan, nil
	}
	var err error
	if plan.subject, plan.body, err = parseTemplates(name, c); err != nil {
		return nil, err
	}
	if c.Contacts != nil {
		if plan.addresses, err = deps.Contacts.ReadAddresses(ctx, run, *c.Contacts); err != nil {
			return nil, err
		}
	}
	if name == "webhook" {
		plan.secret, err = deps.Secrets.GetSecret(ctx, WebhookSecretName(deps.Stage, run.ProgramID))
	}
	return plan, err
}

func parseTemplates(name string, c store.Channel) (subject, body *template.Template, err error) {
	subjectText, bodyText := pickText(c.Subject, defaultSubject), pickText(c.Body, defaultBody)
	if name == "sms" {
		bodyText = pickText(c.Body, defaultSMS)
	}
	if subject, err = template.New(name + "-subject").Option("missingkey=error").Parse(subjectText); err != nil {
		return nil, nil, fmt.Errorf("parse the %s subject template: %w", name, err)
	}
	if body, err = template.New(name + "-body").Option("missingkey=error").Parse(bodyText); err != nil {
		return nil, nil, fmt.Errorf("parse the %s body template: %w", name, err)
	}
	return subject, body, nil
}

func pickText(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func renderAsk(tpl *template.Template, a store.Action, links AnswerLinks) (string, error) {
	var b strings.Builder
	m := message{Subject: a.Subject, Field: a.Field, Program: a.ProgramID, AnswerURL: links.AnswerURL, OptOutURL: links.OptOutURL}
	if err := tpl.Execute(&b, m); err != nil {
		return "", fmt.Errorf("render ask %s: %w", a.ActionID, err)
	}
	return b.String(), nil
}

func (o *outbox) sendAll(ctx context.Context, allowed []store.Action, summary *Summary) ([]store.Action, error) {
	var done []store.Action
	for i := range allowed {
		a, sent, err := o.executeAsk(ctx, allowed[i])
		if err != nil {
			return done, err
		}
		if !sent {
			summary.Skipped++
			continue
		}
		if a.Status == store.StatusExecuted {
			summary.Executed++
		} else {
			summary.Failed++
		}
		done = append(done, a)
	}
	return done, nil
}

func (o *outbox) executeAsk(ctx context.Context, a store.Action) (store.Action, bool, error) {
	a.Status = store.StatusSending
	claimed, err := o.deps.Actions.MoveAction(ctx, &a, store.StatusAllowed)
	if err != nil || !claimed {
		return a, false, err
	}
	attempts, reason := 0, ""
	if o.replay {
		a.Channel = ChannelReplay
	} else {
		attempts, reason = o.deliver(ctx, a)
	}
	a.Status, a.Attempts, a.Reason, a.ExecutedAt = store.StatusExecuted, attempts, reason, o.deps.Now().UTC().Truncate(time.Second)
	if reason != "" {
		a.Status = store.StatusFailed
	}
	if _, err := o.deps.Actions.MoveAction(ctx, &a, store.StatusSending); err != nil {
		return a, true, err
	}
	return a, true, nil
}

func (o *outbox) deliver(ctx context.Context, a store.Action) (attempts int, reason string) {
	plan := o.channels[a.Channel]
	if plan == nil || !plan.Enabled {
		return 0, ReasonDisabled
	}
	to := plan.URL
	if a.Channel != "webhook" {
		to = plan.addresses[a.Subject]
	}
	if to == "" {
		return 0, ReasonNoContact
	}
	send, err := o.buildSend(plan, a, to)
	if err != nil {
		return 0, err.Error()
	}
	return o.sendWithRetry(ctx, send)
}

func (o *outbox) buildSend(plan *channelPlan, a store.Action, to string) (func(context.Context) error, error) {
	links, err := o.deps.Links(a)
	if err != nil {
		return nil, err
	}
	body, err := renderAsk(plan.body, a, links)
	if err != nil {
		return nil, err
	}
	switch a.Channel {
	case "email":
		subject, err := renderAsk(plan.subject, a, links)
		if err != nil {
			return nil, err
		}
		m := EmailMessage{From: plan.From, To: to, Subject: subject, Body: body}
		return func(ctx context.Context) error { _, err := o.deps.Sender.SendEmail(ctx, m); return err }, nil
	case "sms":
		return func(ctx context.Context) error { _, err := o.deps.Sender.PublishSMS(ctx, to, body); return err }, nil
	}
	payload, err := buildWebhookBody(a, links)
	return func(ctx context.Context) error { return o.postWebhook(ctx, to, plan.secret, payload) }, err
}

func buildWebhookBody(a store.Action, links AnswerLinks) ([]byte, error) {
	body, err := json.Marshal(map[string]string{
		"type": eventAsk, "program": a.ProgramID, "runId": a.RunID, "actionId": a.ActionID, "subject": a.Subject,
		"field": a.Field, "answerUrl": links.AnswerURL, "optOutUrl": links.OptOutURL,
	})
	if err != nil {
		return nil, fmt.Errorf("encode the webhook body of %s: %w", a.ActionID, err)
	}
	return body, nil
}

func (o *outbox) postWebhook(ctx context.Context, url string, secret, body []byte) error {
	status, err := o.deps.Sender.PostWebhook(ctx, url, secret, body)
	switch {
	case err != nil:
		return err
	case IsRetryableStatus(status):
		return fmt.Errorf("%w: status %d", ErrRetryable, status)
	case status < 200 || status > 299:
		return fmt.Errorf("%w: status %d", errClientStatus, status)
	}
	return nil
}

func (o *outbox) sendWithRetry(ctx context.Context, send func(context.Context) error) (attempts int, reason string) {
	backoff := firstBackoff
	for attempts = 1; ; attempts++ {
		err := send(ctx)
		if err == nil {
			return attempts, ""
		}
		if !errors.Is(err, ErrRetryable) || attempts > SendRetries {
			return attempts, err.Error()
		}
		if err := o.deps.Sleep(ctx, backoff+o.deps.Jitter(backoff)); err != nil {
			return attempts, err.Error()
		}
		backoff *= 2
	}
}

type executedEvent struct {
	RunID          string   `json:"runId"`
	ProgramID      string   `json:"programId"`
	ProgramVersion int      `json:"programVersion"`
	Kind           string   `json:"kind"`
	Status         string   `json:"status"`
	ActionIDs      []string `json:"actionIds"`
}

const eventBatchSize = 100

func buildRecord(a *store.Action) chooser.ActionRecord {
	at := chooser.FormatTimestamp(a.ExecutedAt)
	id, arm := a.ActionID, string(chooser.ArmTreated)
	if a.Arm != "" {
		arm = a.Arm
	}
	rec := chooser.ActionRecord{
		RunID: a.RunID, Program: a.ProgramID, GapID: a.GapID, Subject: a.Subject, Kind: a.Kind, Status: a.Status,
		ActionID: &id, ChosenAt: at, ExecutedAt: &at, PSuccess: &a.PSuccess, Cost: &a.Cost, EV: &a.EV, PersonKey: &a.PersonKey, Arm: &arm,
	}
	if a.Reason != "" {
		reason := a.Reason
		rec.Note = &reason
	}
	return rec
}

func (o *outbox) recordAll(ctx context.Context, done []store.Action) error {
	records := make([]chooser.ActionRecord, len(done))
	byStatus := map[string][]string{}
	for i := range done {
		records[i] = buildRecord(&done[i])
		byStatus[done[i].Status] = append(byStatus[done[i].Status], done[i].ActionID)
	}
	if err := o.deps.Records.PutActionRecords(ctx, records); err != nil {
		return fmt.Errorf("record asks of run %s: %w", o.run.RunID, err)
	}
	for _, status := range []string{store.StatusExecuted, store.StatusFailed} {
		ids := byStatus[status]
		for start := 0; start < len(ids); start += eventBatchSize {
			event := executedEvent{o.run.RunID, o.run.ProgramID, o.run.ProgramVersion, Kind, status, ids[start:min(start+eventBatchSize, len(ids))]}
			if err := o.deps.Events.Publish(ctx, EventActionExecuted, event); err != nil {
				return fmt.Errorf("emit %s for run %s: %w", EventActionExecuted, o.run.RunID, err)
			}
		}
	}
	return nil
}
