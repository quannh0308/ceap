package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	StepArbitrate = "arbitrate"
)

type proposalReader interface {
	ReadProposalFile(ctx context.Context, runID, kind string) ([]chooser.Proposal, error)
}

type executorReader interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type optOutReader interface {
	FindOptedOut(ctx context.Context, programID string, personKeys []string) (map[string]bool, error)
}

type actionPutter interface {
	PutActions(ctx context.Context, items []store.Action) (int, error)
}

type arbitrateDeps struct {
	runs      runState
	programs  program.Store
	executors executorReader
	files     proposalReader
	contacts  ask.ContactReader
	optOuts   optOutReader
	budgets   arbiter.BudgetStore
	actions   actionPutter
	batches   batchWriter
	batchSize int
	limits    arbiter.ChannelLimits
	share     float64
	events    publisher
	personKey func(address string) string
	rules     unitRules
	now       func() time.Time
}

type arbitrateOutput struct {
	RunID     string `json:"runId"`
	Mode      string `json:"mode"`
	Allowed   int    `json:"allowed"`
	Deferred  int    `json:"deferred"`
	OptedOut  int    `json:"optedOut"`
	NoContact int    `json:"noContact"`
	Batches   int    `json:"batches"`
}

type askBatch struct {
	pending   []arbiter.Pending
	noContact []store.Action
}

func arbitrateRun(ctx context.Context, deps arbitrateDeps, in chooseInput) (arbitrateOutput, error) {
	ref, spec, _, err := loadRun(ctx, deps.runs, deps.programs, in)
	if err != nil {
		return arbitrateOutput{}, err
	}
	out := arbitrateOutput{RunID: ref.RunID, Mode: ref.Mode}
	run, err := deps.runs.GetRun(ctx, ref.RunID)
	if err != nil {
		return out, err
	}
	allowed := map[string][]string{}
	if out, err = arbitrateHolds(ctx, deps, run, spec, out, allowed); err != nil {
		return out, err
	}
	if out, err = arbitrateAsks(ctx, deps, run, spec, out, allowed); err != nil {
		return out, err
	}
	if out.Batches, err = writeBatches(ctx, deps, run, spec, allowed); err != nil {
		return out, err
	}
	return out, publishArbitrated(ctx, deps.events, ref, out)
}

func arbitrateAsks(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, out arbitrateOutput, allowed map[string][]string) (arbitrateOutput, error) {
	cfg, err := deps.executors.GetExecutorConfig(ctx, run.ProgramID, ask.Kind)
	if errors.Is(err, store.ErrExecutorNotConnected) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	batch, err := buildBatch(ctx, deps, run, spec, cfg)
	if err != nil {
		return out, err
	}
	return decideBatch(ctx, deps, run, batch, out, allowed)
}

func buildBatch(ctx context.Context, deps arbitrateDeps, run store.Run, spec program.Spec, cfg store.ExecutorConfig) (askBatch, error) {
	props, err := deps.files.ReadProposalFile(ctx, run.RunID, ask.Kind)
	if err != nil {
		return askBatch{}, err
	}
	contact, err := deps.rules.contact(ctx, run.ProgramID)
	if err != nil {
		return askBatch{}, err
	}
	addresses := map[string]map[string]string{}
	var batch askBatch
	for i := range props {
		p := &props[i]
		if p.Kind != ask.Kind || p.Choice == nil || p.Choice.Index < 0 || p.Choice.Index >= len(spec.Actions) {
			continue
		}
		a := buildAction(run, p, spec.Actions[p.Choice.Index].Channel)
		address, err := resolveAddress(ctx, deps, run, cfg.Channels[a.Channel], a, addresses)
		if err != nil {
			return askBatch{}, err
		}
		if address == "" && cfg.Replay.Enabled {
			address = "replay:" + a.Subject
		}
		if address == "" {
			a.Status, a.Reason = store.StatusFailed, ask.ReasonNoContact
			batch.noContact = append(batch.noContact, a)
			continue
		}
		a.PersonKey = deps.personKey(address)
		shares := arbiter.ShareKeys(deps.limits, run.ProgramID, a.Channel, deps.now(), deps.share)
		pending := arbiter.Pending{Action: a, Spec: spec, Priority: spec.Arbitration.Priority, Shares: shares}
		batch.pending = append(batch.pending, contactShares(contact, pending, deps.now()))
	}
	return batch, nil
}

func buildAction(run store.Run, p *chooser.Proposal, channel string) store.Action {
	chosen := p.Choice.Chosen
	return store.Action{
		RunID: run.RunID, ActionID: autofill.ActionID(run.RunID, p.GapID, p.Kind), ProgramID: run.ProgramID,
		ProgramVersion: run.ProgramVersion, GapID: p.GapID, Subject: p.Subject, Field: p.Field, Kind: p.Kind, Value: p.Value,
		Channel: channel, ApprovedBy: run.ApprovedBy, PSuccess: chosen.PSuccess, Cost: chosen.Cost, EV: chosen.EV,
		Considered: p.Choice.Considered, Arm: string(p.Arm),
	}
}

func resolveAddress(ctx context.Context, deps arbitrateDeps, run store.Run, c store.Channel, a store.Action, cache map[string]map[string]string) (string, error) {
	if a.Channel == "webhook" {
		return c.URL, nil
	}
	if c.Contacts == nil {
		return "", nil
	}
	if _, ok := cache[a.Channel]; !ok {
		found, err := deps.contacts.ReadAddresses(ctx, run, *c.Contacts)
		if err != nil {
			return "", err
		}
		cache[a.Channel] = found
	}
	return cache[a.Channel][a.Subject], nil
}

func decideBatch(ctx context.Context, deps arbitrateDeps, run store.Run, batch askBatch, out arbitrateOutput, allowed map[string][]string) (arbitrateOutput, error) {
	keys := make([]string, len(batch.pending))
	for i := range batch.pending {
		keys[i] = batch.pending[i].Action.PersonKey
	}
	optedOut, err := deps.optOuts.FindOptedOut(ctx, run.ProgramID, keys)
	if err != nil {
		return out, err
	}
	kept, dropped := arbiter.DropOptedOut(batch.pending, optedOut)
	decisions, err := arbiter.ArbitrateBatch(ctx, deps.budgets, arbiter.UTCDay(deps.now()), kept)
	if err != nil {
		return out, err
	}
	if _, err := deps.actions.PutActions(ctx, batch.noContact); err != nil {
		return out, err
	}
	out.OptedOut, out.NoContact = dropped, len(batch.noContact)
	return tallyDecisions(out, decisions, ask.Kind, allowed), nil
}

func tallyDecisions(out arbitrateOutput, decisions []arbiter.Decision, kind string, allowed map[string][]string) arbitrateOutput {
	for _, d := range decisions {
		if d.Status == store.StatusDeferred {
			out.Deferred++
			continue
		}
		out.Allowed++
		if d.Status == store.StatusAllowed {
			allowed[kind] = append(allowed[kind], d.ActionID)
		}
	}
	return out
}

type actionsArbitrated struct {
	RunID     string `json:"runId"`
	ProgramID string `json:"programId"`
	Allowed   int    `json:"allowed"`
	Deferred  int    `json:"deferred"`
	OptedOut  int    `json:"optedOut"`
	NoContact int    `json:"noContact"`
}

func publishArbitrated(ctx context.Context, events publisher, ref chooser.RunRef, out arbitrateOutput) error {
	event := actionsArbitrated{ref.RunID, ref.ProgramID, out.Allowed, out.Deferred, out.OptedOut, out.NoContact}
	if err := events.Publish(ctx, "ActionsArbitrated", event); err != nil {
		return fmt.Errorf("emit ActionsArbitrated for run %s: %w", ref.RunID, err)
	}
	return nil
}
