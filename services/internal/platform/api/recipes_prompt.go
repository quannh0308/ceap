package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	promptColumns = 80
	promptMadeHow = "prompt"
	idTries       = 5
)

// promptScope is what the prompt filler sees of a family: tables with column meanings, no personal or hashed
// columns, the family's units, its fee policy and the recipes it has.
func (s *Server) promptScope(ctx context.Context, d RecipeDeps, family string) (mr.PromptScope, error) {
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return mr.PromptScope{}, err
	}
	facts := factsOf(f)
	fee, err := s.peakFee(ctx, f.ID)
	if err != nil {
		return mr.PromptScope{}, err
	}
	facts.FeePolicy = fee != nil
	list, err := d.Store.List(ctx, family)
	if err != nil {
		return mr.PromptScope{}, err
	}
	sc := mr.PromptScope{Family: family, Main: f.ID, Tables: promptTables(f), Facts: facts,
		Extra: func(r mr.Recipe) []mr.Problem {
			_, problems := s.saveReady(ctx, r, f)
			return problems
		}}
	for i := range f.Labels {
		l := f.Labels[i]
		sc.Labels = append(sc.Labels, mr.PromptLabel{Table: l.Dataset, Column: l.Column, Positive: l.Positive})
	}
	if f.Group.Main != "" {
		sc.Main = f.Group.Main
	}
	for _, r := range list {
		sc.Existing = append(sc.Existing, r.RecipeID)
	}
	return sc, nil
}

func promptTables(f home.Family) []mr.PromptTable {
	out := []mr.PromptTable{}
	for i := range f.Members {
		t := f.Members[i].Table
		pt := mr.PromptTable{Name: t.Dataset, Rows: llm.Count(t.Rows), RowNoun: f.Nouns[t.Dataset], Key: t.Key, Time: t.Time, Columns: []mr.PromptColumn{}}
		var meaning map[string]string
		var personal []string
		if t.Notes != nil {
			meaning, personal = t.Notes.Meaning, t.Notes.PII
			for c := range t.Notes.Personal {
				personal = append(personal, c)
			}
		}
		for j := range t.Columns {
			c := &t.Columns[j]
			if strings.HasSuffix(c.Name, dataset.HashSuffix) || c.Masked || slices.Contains(personal, c.Name) || len(pt.Columns) >= promptColumns {
				continue
			}
			pt.Columns = append(pt.Columns, mr.PromptColumn{Name: c.Name, Type: c.Type, Meaning: meaning[c.Name]})
		}
		out = append(out, pt)
	}
	return out
}

func (s *Server) createFromPrompt(ctx context.Context, d RecipeDeps, family, prompt string) (gen.CreateRecipeResponseObject, error) {
	if s.deps.FreeAsk.Model == nil {
		return gen.CreateRecipe501JSONResponse{NotImplementedJSONResponse: notBuilt("a recipe from a prompt on a stage with no AI model")}, nil
	}
	sc, err := s.promptScope(ctx, d, family)
	if err != nil {
		return nil, err
	}
	filled, err := mr.FillRecipe(ctx, s.deps.FreeAsk.Model, sc, prompt)
	logPrompt(ctx, family, "", filled, err)
	if refused, ok := refusedOf(err); ok {
		return gen.CreateRecipe200JSONResponse(refused), nil
	}
	if err != nil {
		return nil, err
	}
	r, err := s.readyFilled(ctx, family, filled.Recipe)
	if err != nil {
		return nil, err
	}
	base := r.RecipeID
	for n := 2; ; n++ {
		err = d.Store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: s.deps.Actor(ctx), MadeHow: promptMadeHow})
		if !errors.Is(err, mr.ErrExists) || n > idTries {
			break
		}
		r.RecipeID = fmt.Sprintf("%s-%d", base, n)
	}
	if err != nil {
		return nil, err
	}
	if err := storeBlocks(ctx, d, r); err != nil {
		return nil, err
	}
	return gen.CreateRecipe200JSONResponse(promptSaved(r, 1, filled)), nil
}

// readyFilled is a filled recipe as it is saved: with the family's plan kept for an event label, as a JSON save keeps it.
func (s *Server) readyFilled(ctx context.Context, family string, r mr.Recipe) (mr.Recipe, error) {
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return r, err
	}
	kept, _ := s.saveReady(ctx, r, f)
	return kept, nil
}

func (s *Server) proposeFromPrompt(ctx context.Context, d RecipeDeps, req gen.ProposeRecipeBlockRequestObject) (gen.ProposeRecipeBlockResponseObject, error) {
	if s.deps.FreeAsk.Model == nil {
		return gen.ProposeRecipeBlock501JSONResponse{NotImplementedJSONResponse: notBuilt("block settings from a prompt on a stage with no AI model")}, nil
	}
	base, n, err := s.latestRecipe(ctx, d, req.Rid)
	if err != nil {
		return nil, err
	}
	if base.Family != req.Id {
		return nil, fmt.Errorf("recipe %s in %s: %w", req.Rid, req.Id, mr.ErrNotFound)
	}
	sc, err := s.promptScope(ctx, d, req.Id)
	if err != nil {
		return nil, err
	}
	filled, err := mr.FillBlock(ctx, s.deps.FreeAsk.Model, sc, base, string(req.Block), *req.Body.Prompt)
	logPrompt(ctx, req.Id, string(req.Block), filled, err)
	if refused, ok := refusedOf(err); ok {
		return gen.ProposeRecipeBlock200JSONResponse(refused), nil
	}
	if err != nil {
		return nil, err
	}
	r, err := s.readyFilled(ctx, req.Id, filled.Recipe)
	if err != nil {
		return nil, err
	}
	block := r.Block(string(req.Block))
	c, _ := mr.ContractOf(string(req.Block))
	if err := d.Store.PutBlock(ctx, r.RecipeID, mr.BlockVersion{Block: string(req.Block), Version: block.Version, Body: mustBody(block), Contract: c.Contract}); err != nil && !errors.Is(err, mr.ErrExists) {
		return nil, err
	}
	if err := storeBlocks(ctx, d, r); err != nil {
		return nil, err
	}
	if err := d.Store.PutVersion(ctx, r, mr.Version{Version: n + 1, MadeBy: s.deps.Actor(ctx), MadeHow: promptMadeHow, From: n}); err != nil {
		return nil, err
	}
	return gen.ProposeRecipeBlock200JSONResponse(promptSaved(r, n+1, filled)), nil
}

func logPrompt(ctx context.Context, family, block string, f mr.Filled, err error) {
	outcome := "recipe"
	if err != nil {
		outcome = "refused"
	}
	slog.InfoContext(ctx, "prompt to recipe", "family", family, "block", block, "outcome", outcome, "calls", f.Calls, "usd", f.CostUSD)
}

func refusedOf(err error) (gen.RecipeSaved, bool) {
	if !errors.Is(err, mr.ErrCannot) {
		return gen.RecipeSaved{}, false
	}
	return gen.RecipeSaved{Saved: false, Problems: []gen.RecipeProblem{{Field: "prompt", Reason: err.Error()}}, NotFilled: &[]string{}}, true
}

func promptSaved(r mr.Recipe, version int, f mr.Filled) gen.RecipeSaved {
	out := savedOf(r, version, nil)
	notFilled := f.NotFilled
	out.NotFilled = &notFilled
	if len(f.Notes) > 0 && out.Words != nil {
		words := append([]gen.RecipeSentence{{Block: "note", Sentence: strings.Join(f.Notes, " ")}}, *out.Words...)
		out.Words = &words
	}
	return out
}

func mustBody(b mr.Block) string {
	raw, _ := json.Marshal(b)
	return string(raw)
}
