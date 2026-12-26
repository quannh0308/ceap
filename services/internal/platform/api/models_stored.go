package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// The Models list is built once per change and stored, so a read serves the stored rows instead of reading every
// family's models, every recipe's live pointer and every program again. Every write a person makes through the API and
// every event this function handles marks the list changed and asks for a fresh build; a recipe flow's end reaches it
// through its own rule. A change made elsewhere shows once the stored list ages past modelListStale.
const (
	modelListPK      = "MODEL_LIST"
	modelListChanges = "CHANGES"
	modelListIndex   = "INDEX"
	modelListPrefix  = "LIST#"
	// modelListFormat changes when the stored rows change shape, so a list stored by older code is built again.
	modelListFormat = 1
	// modelListStale is how old a stored list grows before a read asks for a fresh one while it still serves it.
	modelListStale = 15 * time.Minute
	// modelListTooOld is the oldest stored list a read serves; an older one is built again before it is served.
	modelListTooOld = 2 * time.Hour
	// systemChangeGrace is how long a list stored before a change the system made is still served while the build that
	// change asked for runs. A list stored before a person's own change is never served.
	systemChangeGrace = 2 * time.Minute
	// refreshAskedFor keeps many changes in a burst to one fresh build; the build reads the changes again at its end.
	refreshAskedFor = 30 * time.Second
	refreshRounds   = 3
	// modelListMaxBytes keeps a stored list inside one table item; a larger list is served as built and not stored.
	modelListMaxBytes = 350_000
	// listUnusedFor drops a reach's stored list from the fresh builds once nobody has read it for this long.
	listUnusedFor = 7 * 24 * time.Hour
)

// ModelsLater asks this function for a fresh Models list in the background.
type ModelsLater interface {
	RefreshModelsLater(ctx context.Context) error
}

// ModelListRunner is the part of the events runner that keeps the stored Models list.
type ModelListRunner interface {
	RefreshModels(ctx context.Context) error
	ModelsChanged(ctx context.Context, byPerson bool)
}

type modelListEvent struct {
	RefreshModels string `json:"refreshModels"`
	ModelsChanged string `json:"modelsChanged"`
}

func (m LambdaMiner) RefreshModelsLater(ctx context.Context) error {
	body, err := json.Marshal(modelListEvent{RefreshModels: "changed"})
	if err != nil {
		return fmt.Errorf("encode the Models list event: %w", err)
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start building the Models list: %w", err)
	}
	return nil
}

// storedModelList is one reach's built Models list: the shown rows, then the folded ones, and the unit groups.
type storedModelList struct {
	Format int `json:"format"`
	// Code is the build that made the list; a list another build made is served while this build makes its own.
	Code      string          `json:"code"`
	BuiltFrom time.Time       `json:"builtFrom"`
	Items     []gen.ModelRow  `json:"items"`
	Groups    []gen.UnitGroup `json:"groups"`
}

// modelChanges are the last changes that may move the Models list, and when a fresh build was last asked for.
type modelChanges struct {
	Person time.Time `json:"person"`
	System time.Time `json:"system"`
	Asked  time.Time `json:"asked"`
}

// listUse is one stored list a fresh build rebuilds: the reach it was built with and when a read last needed it.
type listUse struct {
	Spec access.Spec `json:"spec"`
	Used time.Time   `json:"used"`
}

type listFreshness int

const (
	listFresh listFreshness = iota
	listAging
	listMissing
)

// freshness says whether a stored list may be served: fresh, aging (served, with a fresh build asked for) or missing.
// A list made by another build ages, so a deploy shows its rows within one build.
func freshness(kept storedModelList, found bool, ch modelChanges, now time.Time, code string) listFreshness {
	age := now.Sub(kept.BuiltFrom)
	switch {
	case !found || kept.Format != modelListFormat || kept.BuiltFrom.Before(ch.Person) || age > modelListTooOld:
		return listMissing
	case kept.BuiltFrom.Before(ch.System) && now.Sub(ch.System) > systemChangeGrace:
		return listMissing
	case kept.BuiltFrom.Before(ch.System) || age > modelListStale || kept.Code != code:
		return listAging
	}
	return listFresh
}

// listParts are the parts of a Models list build beyond its rows: each row's sources, the surface check of the whole
// list, the check of every model's page, and the unit groups.
type listParts struct{ sources, surface, views, groups bool }

// wholeList is what a stored list is built with: every part for the whole list, the sources only for one unit's list.
func wholeList(spec access.Spec) listParts {
	return listParts{sources: true, surface: spec.Within == "", views: spec.Within == "", groups: true}
}

// readModelList is the reach's Models list: the stored one while it is fresh, else built now and stored. A stage that
// cannot ask for a fresh build builds the list on every read, with the parts the read asks for.
func (s *Server) readModelList(ctx context.Context, reach access.Reach, parts listParts) (storedModelList, error) {
	if s.deps.Home.Blobs == nil || s.deps.ModelsLater == nil {
		return s.buildModelList(ctx, reach, parts)
	}
	key, spec, err := reach.ListKey(ctx)
	if err != nil {
		return storedModelList{}, err
	}
	now := s.deps.Now()
	ch := s.readModelChanges(ctx)
	kept, found := s.readStoredList(ctx, key)
	switch freshness(kept, found, ch, now, s.cfg.Version) {
	case listFresh:
		return kept, nil
	case listAging:
		s.askModelRefresh(ctx, ch, now)
		return kept, nil
	}
	return s.storeModelList(ctx, key, spec, reach)
}

// storeModelList builds the reach's list, stores it and records the reach for the fresh builds to come.
func (s *Server) storeModelList(ctx context.Context, key string, spec access.Spec, reach access.Reach) (storedModelList, error) {
	from := s.deps.Now()
	list, err := s.buildModelList(ctx, reach, wholeList(spec))
	if err != nil {
		return list, err
	}
	list.BuiltFrom = from
	if err := s.putStoredList(ctx, key, list); err != nil {
		slog.WarnContext(ctx, "keeping the Models list failed; the next read builds it again", "list", key, "error", err)
	}
	s.useList(ctx, key, spec)
	return list, nil
}

// buildModelList reads every row of the reach's Models list and the unit groups, with the parts asked for.
func (s *Server) buildModelList(ctx context.Context, reach access.Reach, parts listParts) (storedModelList, error) {
	ctx = access.WithReach(ctx, reach)
	t := newStageTimer()
	shown, folded, live, err := s.modelListRows(ctx, reach, t)
	if err != nil {
		return storedModelList{}, err
	}
	items := nameApart(s.convertModelRows(ctx, shown))
	if parts.sources {
		items = s.sourceModelRows(ctx, items)
		t.mark("convert and sources")
	}
	foldedItems := s.foldedRows(ctx, folded, live)
	if parts.surface {
		s.checkModelsSurface(ctx, live, append(slices.Clone(items), foldedItems...))
	}
	if parts.views {
		s.checkModelViews(ctx, items)
		t.mark("model views")
	}
	t.log(ctx, "the Models list")
	list := storedModelList{Format: modelListFormat, Code: s.cfg.Version, Items: append(items, foldedItems...)}
	if parts.groups {
		if list.Groups, err = s.groupModels(ctx, items); err != nil {
			return storedModelList{}, err
		}
	}
	return list, nil
}

// RefreshModels builds every stored Models list again, and again while changes keep arriving during a build.
func (s *Server) RefreshModels(ctx context.Context) error {
	if s.deps.Home.Blobs == nil || s.deps.ModelsLater == nil {
		return nil
	}
	for range refreshRounds {
		from := s.deps.Now()
		if err := s.rebuildLists(ctx, from); err != nil {
			return err
		}
		ch := s.readModelChanges(ctx)
		if !ch.Person.After(from) && !ch.System.After(from) {
			return nil
		}
	}
	return nil
}

// rebuildLists builds each stored list a read needed lately, as of from, and forgets the lists nobody reads.
func (s *Server) rebuildLists(ctx context.Context, from time.Time) error {
	uses := s.readListUses(ctx)
	for key, u := range uses {
		if from.Sub(u.Used) > listUnusedFor {
			delete(uses, key)
			continue
		}
		list, err := s.buildModelList(ctx, s.deps.Access.ListReach(key, u.Spec), wholeList(u.Spec))
		if err != nil {
			return fmt.Errorf("build the Models list %s: %w", key, err)
		}
		list.BuiltFrom = from
		if err := s.putStoredList(ctx, key, list); err != nil {
			return err
		}
	}
	return s.putJSON(ctx, modelListIndex, uses)
}

// ModelsChanged records a change that may move the Models list and asks for a fresh build, once per burst.
func (s *Server) ModelsChanged(ctx context.Context, byPerson bool) {
	if s.deps.Home.Blobs == nil || s.deps.ModelsLater == nil {
		return
	}
	now := s.deps.Now()
	ch := s.readModelChanges(ctx)
	if byPerson {
		ch.Person = now
	} else {
		ch.System = now
	}
	s.askModelRefreshAfter(ctx, ch, now)
}

func (s *Server) askModelRefresh(ctx context.Context, ch modelChanges, now time.Time) {
	if now.Sub(ch.Asked) > refreshAskedFor {
		s.askModelRefreshAfter(ctx, ch, now)
	}
}

// askModelRefreshAfter stores the changes and starts a fresh build unless one was asked for moments ago.
func (s *Server) askModelRefreshAfter(ctx context.Context, ch modelChanges, now time.Time) {
	ask := now.Sub(ch.Asked) > refreshAskedFor
	if ask {
		ch.Asked = now
	}
	if err := s.putJSON(ctx, modelListChanges, ch); err != nil {
		slog.WarnContext(ctx, "recording a Models list change failed; the stored list ages out instead", "error", err)
		return
	}
	if ask {
		if err := s.deps.ModelsLater.RefreshModelsLater(ctx); err != nil {
			slog.WarnContext(ctx, "asking for a fresh Models list failed; the next read builds it", "error", err)
		}
	}
}

// useList records that a read needed the reach's list; it writes only when the record is missing or a day old.
func (s *Server) useList(ctx context.Context, key string, spec access.Spec) {
	uses := s.readListUses(ctx)
	now := s.deps.Now()
	if u, ok := uses[key]; ok && now.Sub(u.Used) < 24*time.Hour {
		return
	}
	uses[key] = listUse{Spec: spec, Used: now}
	if err := s.putJSON(ctx, modelListIndex, uses); err != nil {
		slog.WarnContext(ctx, "recording a Models list reach failed", "list", key, "error", err)
	}
}

func (s *Server) readModelChanges(ctx context.Context) modelChanges {
	var ch modelChanges
	s.getJSON(ctx, modelListChanges, &ch)
	return ch
}

func (s *Server) readListUses(ctx context.Context) map[string]listUse {
	uses := map[string]listUse{}
	s.getJSON(ctx, modelListIndex, &uses)
	if uses == nil {
		uses = map[string]listUse{}
	}
	return uses
}

func (s *Server) getJSON(ctx context.Context, sk string, into any) {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, modelListPK, sk)
	if err != nil || !ok {
		return
	}
	if err := json.Unmarshal(body, into); err != nil {
		slog.WarnContext(ctx, "a Models list record could not be read; it starts again", "record", sk, "error", err)
	}
}

func (s *Server) putJSON(ctx context.Context, sk string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode the Models list %s: %w", sk, err)
	}
	return s.deps.Home.Blobs.PutBlob(ctx, modelListPK, sk, body, s.deps.Now())
}

// readStoredList reads a reach's stored list; one that cannot be read counts as missing.
func (s *Server) readStoredList(ctx context.Context, key string) (storedModelList, bool) {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, modelListPK, modelListPrefix+key)
	if err != nil || !ok {
		return storedModelList{}, false
	}
	raw, err := base64.StdEncoding.DecodeString(string(body))
	if err != nil {
		return storedModelList{}, false
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return storedModelList{}, false
	}
	plainBody, err := io.ReadAll(zr)
	if err != nil {
		return storedModelList{}, false
	}
	var list storedModelList
	if json.Unmarshal(plainBody, &list) != nil {
		return storedModelList{}, false
	}
	return list, true
}

// putStoredList keeps a list zipped, so a list of hundreds of models fits one item; a larger one is not kept.
func (s *Server) putStoredList(ctx context.Context, key string, list storedModelList) error {
	body, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("encode the Models list %s: %w", key, err)
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(body); err != nil {
		return fmt.Errorf("zip the Models list %s: %w", key, err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("zip the Models list %s: %w", key, err)
	}
	encoded := base64.StdEncoding.EncodeToString(zipped.Bytes())
	if len(encoded) > modelListMaxBytes {
		return fmt.Errorf("the Models list %s is %d bytes zipped, over the %d an item holds", key, len(encoded), modelListMaxBytes)
	}
	return s.deps.Home.Blobs.PutBlob(ctx, modelListPK, modelListPrefix+key, []byte(encoded), s.deps.Now())
}
