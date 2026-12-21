package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	kbIndexPrefix = "KB#"
	kbIndexSK     = "INDEX"
	refreshCapUSD = 0.25
)

type refreshEvent struct {
	UnderstandingRefresh string `json:"understandingRefresh"`
}

// StartRefresh starts the knowledge base refresh of a family in the background.
func (m LambdaMiner) StartRefresh(ctx context.Context, family string) error {
	body, err := json.Marshal(refreshEvent{UnderstandingRefresh: family})
	if err != nil {
		return err
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start the understanding refresh of %s: %w", family, err)
	}
	return nil
}

// kbIndex is the document ids the knowledge base holds for a family, with the hash of the entries they came from.
type kbIndex struct {
	IDs      []string `json:"ids"`
	Hash     string   `json:"hash"`
	Versions []int    `json:"versions"`
	At       string   `json:"at"`
	Refused  int      `json:"refused"`
}

// KBWriter is the knowledge base as the refresh writes it.
type KBWriter interface {
	Write(ctx context.Context, entries []askceap.Entry) error
	Delete(ctx context.Context, ids []string) error
}

// RefreshUnderstanding writes the entries of what CEAP understood about a family from stored records only, and
// deletes the entries of older versions. It runs no query: a story or questions not stored yet are left out.
func (s *Server) RefreshUnderstanding(ctx context.Context, family string) error {
	w, ok := s.deps.FreeAsk.Knowledge.(KBWriter)
	if !ok || s.deps.Home.Blobs == nil {
		return nil
	}
	src, err := s.understandingSource(ctx, family)
	if err != nil {
		return err
	}
	entries, refused := askceap.BuildEntries(src)
	for i := range refused {
		slog.InfoContext(ctx, "entry refused", "dataset", refused[i].Dataset, "version", refused[i].Version, "kind", refused[i].Kind)
	}
	old, _, err := s.readKBIndex(ctx, family)
	if err != nil {
		return err
	}
	next := indexOf(entries, len(refused), s.deps.Now().UTC().Format("2006-01-02T15:04:05Z"))
	if next.Hash == old.Hash {
		return nil
	}
	if _, err := s.deps.Limits.CheckStart(ctx, src.Unit, org.KindAI, refreshCapUSD, s.deps.Now()); err != nil {
		return fmt.Errorf("check the refresh budget of %s: %w", family, err)
	}
	if err := w.Write(ctx, entries); err != nil {
		return fmt.Errorf("write the entries of %s: %w", family, err)
	}
	if err := w.Delete(ctx, stale(old.IDs, next.IDs)); err != nil {
		return fmt.Errorf("delete the old entries of %s: %w", family, err)
	}
	return s.writeKBIndex(ctx, family, next)
}

func indexOf(entries []askceap.Entry, refused int, at string) kbIndex {
	h := sha256.New()
	out := kbIndex{At: at, Refused: refused}
	for i := range entries {
		out.IDs = append(out.IDs, entries[i].ID)
		h.Write([]byte(entries[i].ID + "\x00" + entries[i].Text + "\x00"))
		if !slices.Contains(out.Versions, entries[i].Meta.Version) {
			out.Versions = append(out.Versions, entries[i].Meta.Version)
		}
	}
	out.Hash = hex.EncodeToString(h.Sum(nil)[:12])
	return out
}

func stale(old, next []string) []string {
	var out []string
	for _, id := range old {
		if !slices.Contains(next, id) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) readKBIndex(ctx context.Context, family string) (idx kbIndex, found bool, err error) {
	body, found, err := s.deps.Home.Blobs.GetBlob(ctx, kbIndexPrefix+family, kbIndexSK)
	if err != nil || !found {
		return kbIndex{}, false, err
	}
	err = json.Unmarshal(body, &idx)
	return idx, true, err
}

func (s *Server) writeKBIndex(ctx context.Context, family string, idx kbIndex) error {
	body, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return s.deps.Home.Blobs.PutBlob(ctx, kbIndexPrefix+family, kbIndexSK, body, s.deps.Now())
}

// DeleteUnderstanding deletes every entry the index names for a family, and the index, for a deleted dataset.
func (s *Server) DeleteUnderstanding(ctx context.Context, family string) error {
	w, ok := s.deps.FreeAsk.Knowledge.(KBWriter)
	if !ok || s.deps.Home.Blobs == nil {
		return nil
	}
	old, found, err := s.readKBIndex(ctx, family)
	if err != nil || !found {
		return err
	}
	if err := w.Delete(ctx, old.IDs); err != nil {
		return err
	}
	return s.writeKBIndex(ctx, family, kbIndex{At: s.deps.Now().UTC().Format("2006-01-02T15:04:05Z")})
}

func (s *Server) understandingSource(ctx context.Context, family string) (*askceap.Source, error) {
	u, err := s.readUnderstanding(ctx, family)
	if err != nil {
		return nil, err
	}
	src := &askceap.Source{Unit: s.probeGate(ctx, family).unit, At: s.deps.Now().UTC().Format("2006-01-02"), Under: &u}
	if u.Plan != nil {
		picked, err := s.readRole(ctx, u.Family.ID)
		if err != nil {
			return nil, err
		}
		role, _ := cube.PickRole(u.Plan.Shape, picked, cube.RolesOf(*u.Plan, isShop(u.Family)))
		pk, sk := askedKey(*u.Plan, role.ID)
		if err := readBlobInto(ctx, s, pk, sk, &src.Questions); err != nil {
			return nil, err
		}
	}
	_, actions, err := s.suggestActions(ctx, family)
	if err != nil {
		return nil, err
	}
	for i := range actions {
		a := &actions[i]
		if a.Title != "" {
			src.Proposals = append(src.Proposals, askceap.Proposal{ID: a.ID, Title: a.Title, Goal: a.Why, State: a.State})
		}
	}
	return src, nil
}

// startRefresh starts the refresh in the background; a stage with no knowledge base skips it.
// refreshAfter ends a step before it starts the refresh the step hands off to, so the brief the refresh writes ends
// after the step on the timeline.
func (s *Server) refreshAfter(ctx context.Context, family string, finish func()) {
	finish()
	s.startRefresh(ctx, family)
}

// briefAfter ends the questions step, starts the refresh, reads what the models found and the domain, and writes the
// brief again, since a brief written while the questions were being asked read them as not ready, and the domain's
// practice checks read them.
func (s *Server) briefAfter(ctx context.Context, family string, finish func()) {
	s.refreshAfter(ctx, family, finish)
	if s.deps.Writeup.Domain != nil {
		s.rereadFamily(ctx, family)
	}
	if err := s.composeBrief(ctx, family); err != nil {
		slog.WarnContext(ctx, "writing CEAP's brief after the questions failed", "family", family, "error", err)
	}
}

// rereadFamily reads again what the models found and the domain, which the brief reads; a failure leaves the old record.
func (s *Server) rereadFamily(ctx context.Context, family string) {
	f, _, err := s.loadFamily(ctx, family)
	if err == nil {
		err = errors.Join(s.refreshFindings(ctx, f), s.runDomainStep(ctx, f))
	}
	if err != nil {
		slog.WarnContext(ctx, "reading the family again after the questions failed", "family", family, "error", err)
	}
}

func (s *Server) startRefresh(ctx context.Context, family string) {
	if s.deps.FreeAsk.Refresh == nil {
		return
	}
	if err := s.deps.FreeAsk.Refresh.StartRefresh(ctx, family); err != nil {
		slog.WarnContext(ctx, "start the understanding refresh", "family", family, "error", err)
	}
}
