package kb

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	throttleTries = 6
	throttleWait  = 400 * time.Millisecond
)

type attribute struct {
	Key   string `json:"key"`
	Value struct {
		Type   string   `json:"type"`
		String string   `json:"stringValue,omitempty"`
		Number *float64 `json:"numberValue,omitempty"`
		List   []string `json:"stringListValue,omitempty"`
	} `json:"value"`
}

func text(k, v string) attribute {
	a := attribute{Key: k}
	a.Value.Type, a.Value.String = "STRING", v
	return a
}

func attributes(m askceap.Meta) []attribute {
	out := []attribute{text("unit", m.Unit), text("family", m.Family), text("dataset", m.Dataset), text("kind", m.Kind), text("written_at", m.WrittenAt)}
	v := float64(m.Version)
	n := attribute{Key: "version"}
	n.Value.Type, n.Value.Number = "NUMBER", &v
	l := attribute{Key: "read"}
	l.Value.Type, l.Value.List = "STRING_LIST", m.Read
	out = append(out, n, l)
	if m.Strength != "" {
		out = append(out, text("strength", m.Strength))
	}
	return out
}

func document(e *askceap.Entry) map[string]any {
	return map[string]any{
		"content": map[string]any{"dataSourceType": "CUSTOM", "custom": map[string]any{
			"customDocumentIdentifier": map[string]any{"id": e.ID}, "sourceType": "IN_LINE",
			"inlineContent": map[string]any{"type": "TEXT", "textContent": map[string]any{"data": e.Text}}}},
		"metadata": map[string]any{"type": "IN_LINE_ATTRIBUTE", "inlineAttributes": attributes(e.Meta)},
	}
}

// Write ingests entries in pages of 10 and retries a throttled page.
func (c *Client) Write(ctx context.Context, entries []askceap.Entry) error {
	for start := 0; start < len(entries); start += PageSize {
		page := entries[start:min(start+PageSize, len(entries))]
		docs := make([]map[string]any, 0, len(page))
		for i := range page {
			docs = append(docs, document(&page[i]))
			c.estimate(ctx, len(page[i].Text))
		}
		if err := c.retry(ctx, http.MethodPut, "/datasources/"+c.DataSource+"/documents", map[string]any{"documents": docs}, nil); err != nil {
			return err
		}
	}
	return nil
}

// Delete deletes documents by id in pages of 10.
func (c *Client) Delete(ctx context.Context, ids []string) error {
	for start := 0; start < len(ids); start += PageSize {
		var refs []map[string]any
		for _, id := range ids[start:min(start+PageSize, len(ids))] {
			refs = append(refs, map[string]any{"dataSourceType": "CUSTOM", "custom": map[string]any{"id": id}})
		}
		if err := c.retry(ctx, http.MethodPost, "/datasources/"+c.DataSource+"/documents/deleteDocuments", map[string]any{"documentIdentifiers": refs}, nil); err != nil {
			return err
		}
	}
	return nil
}

type statusOut struct {
	Details []struct {
		Status string `json:"status"`
	} `json:"documentDetails"`
}

// Pending counts the documents of a page of ids that are not yet indexed or failed.
func (c *Client) Pending(ctx context.Context, ids []string) (pending, failed int, err error) {
	for start := 0; start < len(ids); start += PageSize {
		var refs []map[string]any
		for _, id := range ids[start:min(start+PageSize, len(ids))] {
			refs = append(refs, map[string]any{"dataSourceType": "CUSTOM", "custom": map[string]any{"id": id}})
		}
		var out statusOut
		if err := c.retry(ctx, http.MethodPost, "/datasources/"+c.DataSource+"/documents/getDocuments", map[string]any{"documentIdentifiers": refs}, &out); err != nil {
			return 0, 0, err
		}
		for _, d := range out.Details {
			switch d.Status {
			case "INDEXED":
			case "FAILED", "METADATA_UPDATE_FAILED", "NOT_FOUND":
				failed++
			default:
				pending++
			}
		}
	}
	return pending, failed, nil
}

func (c *Client) retry(ctx context.Context, method, path string, in, out any) error {
	var err error
	wait := throttleWait
	for range throttleTries {
		err = c.call(ctx, method, "bedrock-agent", "/knowledgebases/"+c.KB+path, in, out)
		var e *Error
		if !errors.As(err, &e) || e.Status != http.StatusTooManyRequests && e.Status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
	return err
}
