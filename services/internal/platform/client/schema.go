package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const clearValue = "-"

func (a *API) ConfirmSchema(ctx context.Context, id string, c gen.SchemaConfirmation) (gen.Schema, error) {
	resp, err := a.client.PatchDatasetSchemaWithResponse(ctx, id, c)
	if err != nil {
		return gen.Schema{}, fmt.Errorf("confirm schema %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409, resp.JSON502)
		return gen.Schema{}, fmt.Errorf("confirm schema %s: %w", id, failure)
	}
	return *resp.JSON200, nil
}

func ConfirmDataset(ctx context.Context, api *API, id string, p Prompter, out io.Writer) (gen.Schema, error) {
	d, err := api.FetchDataset(ctx, id)
	if err != nil {
		return gen.Schema{}, err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(d.Schema); err != nil {
		return gen.Schema{}, fmt.Errorf("print proposal: %w", err)
	}
	c, err := AskConfirmation(d, p)
	if err != nil {
		return gen.Schema{}, err
	}
	return api.ConfirmSchema(ctx, id, c)
}

func AskConfirmation(d gen.Dataset, p Prompter) (gen.SchemaConfirmation, error) {
	s := d.Schema
	key := s.EntityKey
	if len(key) == 0 {
		key = s.SuggestedKey
	}
	c := gen.SchemaConfirmation{Version: d.Version}
	var err error
	if c.EntityKey, err = askList(p, "entity key", key); err != nil {
		return c, err
	}
	if c.TimeColumn, err = askText(p, "time column", readString(s.TimeColumn)); err != nil {
		return c, err
	}
	if c.PiiColumns, err = askList(p, "PII columns", s.PiiColumns); err != nil {
		return c, err
	}
	meanings := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(s.Meanings)) {
		text, err := askText(p, "meaning of "+name, s.Meanings[name])
		if err != nil {
			return c, err
		}
		if text != "" {
			meanings[name] = text
		}
	}
	c.Meanings = &meanings
	return c, nil
}

func askText(p Prompter, label, proposed string) (string, error) {
	line, err := p.ReadLine(fmt.Sprintf("%s [%s]", label, proposed))
	if err != nil {
		return "", fmt.Errorf("ask %s: %w", label, err)
	}
	switch strings.TrimSpace(line) {
	case "":
		return proposed, nil
	case clearValue:
		return "", nil
	default:
		return strings.TrimSpace(line), nil
	}
}

func askList(p Prompter, label string, proposed []string) ([]string, error) {
	text, err := askText(p, label, strings.Join(proposed, ","))
	if err != nil {
		return nil, err
	}
	list := []string{}
	for part := range strings.SplitSeq(text, ",") {
		if part = strings.TrimSpace(part); part != "" {
			list = append(list, part)
		}
	}
	return list, nil
}

func readString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
