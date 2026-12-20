package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var ErrSlotsMissing = errors.New("this stage has no slot workflow")

// StartSlotRun runs an installed stage app in place of one stage of an accepted outcome.
func (s *Server) StartSlotRun(ctx context.Context, req gen.StartSlotRunRequestObject) (gen.StartSlotRunResponseObject, error) {
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	runner, ok := s.deps.Home.Learn.(brain.SlotRunner)
	if s.deps.Home.Blobs == nil || !ok {
		return nil, ErrSlotsMissing
	}
	in := req.Body
	entry, err := s.deps.Apps.FindApp(in.App)
	if err != nil {
		return nil, err
	}
	installs, err := s.readInstalls(ctx)
	if err != nil {
		return nil, err
	}
	if _, ok := installs[in.App]; !ok {
		return nil, fmt.Errorf("app %s: %w", in.App, store.ErrAppNotInstalled)
	}
	config := map[string]string{}
	if in.Config != nil {
		config = *in.Config
	}
	now := s.deps.Now().UTC()
	if err := brain.StartSlot(ctx, s.deps.Home.Blobs, runner, f, in.Outcome, &entry.Manifest, string(in.Stage), config, now); err != nil {
		var refused *brain.SlotRefusedError
		if errors.As(err, &refused) {
			return nil, &dataset.FieldError{Field: "body", Reason: refused.Reason}
		}
		return nil, err
	}
	started := now
	return gen.StartSlotRun202JSONResponse{App: in.App, Stage: gen.SlotResultStage(in.Stage), State: "running", StartedAt: &started}, nil
}

// addSlots puts the judged slot apps on each outcome that has a card.
func (s *Server) addSlots(ctx context.Context, f home.Family, out []gen.LearnedModel) error {
	for i := range out {
		if out[i].Card == nil {
			continue
		}
		slots, err := s.listSlots(ctx, f, out[i].Name)
		if err != nil {
			return err
		}
		if len(slots) > 0 {
			out[i].Slots = &slots
		}
	}
	return nil
}

// listSlots reads the slot cards of every stage app on one outcome, newest first.
func (s *Server) listSlots(ctx context.Context, f home.Family, name string) ([]gen.SlotResult, error) {
	if s.deps.Home.Blobs == nil {
		return nil, nil
	}
	var out []gen.SlotResult
	entries := s.deps.Apps.Apps()
	for i := range entries {
		e := &entries[i]
		if len(e.Manifest.Provides.Stages) == 0 {
			continue
		}
		body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, brain.Key(f.ID), brain.SlotKey(name, e.Manifest.App))
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		r, err := decodeSlot(body, e.Manifest.App)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b gen.SlotResult) int { return compareTimes(b.StartedAt, a.StartedAt) })
	return out, nil
}

func decodeSlot(body []byte, appID string) (gen.SlotResult, error) {
	var r gen.SlotResult
	if err := json.Unmarshal(body, &r); err != nil {
		return r, fmt.Errorf("decode the slot card of %s: %w", appID, err)
	}
	if r.App == "" {
		r.App = appID
	}
	if r.Stage == "" {
		r.Stage = gen.SlotResultStage(app.StageFeatures)
	}
	if r.Auc != nil && *r.Auc >= TooGoodAUC && r.State == "passed" {
		no := false
		r.State, r.Champion = "failed", &no
		r.Reason = optionalText(fmt.Sprintf("AUC %.3f is %s", *r.Auc, tooGood))
	}
	return r, nil
}

func compareTimes(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return a.Compare(*b)
}
