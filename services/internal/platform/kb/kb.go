// Package kb writes and reads the knowledge base of what CEAP understood: one Bedrock knowledge base on an S3 Vectors
// index, with a custom data source that CEAP writes to directly. It calls the Bedrock REST APIs, signed with SigV4.
package kb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	service  = "bedrock"
	PageSize = 10
)

// Doer sends one HTTP request.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Client is the knowledge base of one stage.
type Client struct {
	HTTP        Doer
	Credentials aws.CredentialsProvider
	Region      string
	KB          string
	DataSource  string
	Now         func() time.Time
	// Embeds adds the embeddings the knowledge base makes for CEAP to the cost ledger; nil counts nothing.
	Embeds EmbedEstimator
}

// EmbeddingModel is the model the knowledge base embeds entries and queries with.
const EmbeddingModel = "amazon.titan-embed-text-v2:0"

// EmbedEstimator adds an embedding Bedrock makes and does not count, estimated from the text length.
type EmbedEstimator interface {
	EstimateEmbed(ctx context.Context, model string, chars int)
}

func (c *Client) estimate(ctx context.Context, chars int) {
	if c.Embeds != nil {
		c.Embeds.EstimateEmbed(ctx, EmbeddingModel, chars)
	}
}

func (c *Client) call(ctx context.Context, method, host, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://"+host+"."+c.Region+".amazonaws.com"+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build %s: %w", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	creds, err := c.Credentials.Retrieve(ctx)
	if err != nil {
		return fmt.Errorf("read credentials: %w", err)
	}
	sum := sha256.Sum256(body)
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(sum[:]), service, c.Region, c.Now()); err != nil {
		return fmt.Errorf("sign %s: %w", path, err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if resp.StatusCode >= 300 {
		return &Error{Status: resp.StatusCode, Body: string(raw[:min(len(raw), 500)])}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Error is a refused Bedrock call; Status 429 is throttling.
type Error struct {
	Status int
	Body   string
}

func (e *Error) Error() string { return fmt.Sprintf("bedrock %d: %s", e.Status, e.Body) }

type retrieveIn struct {
	Query struct {
		Text string `json:"text"`
	} `json:"retrievalQuery"`
	Config struct {
		Vector struct {
			N      int            `json:"numberOfResults"`
			Filter map[string]any `json:"filter,omitempty"`
		} `json:"vectorSearchConfiguration"`
	} `json:"retrievalConfiguration"`
}

type retrieveOut struct {
	Results []struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
		Metadata map[string]any `json:"metadata"`
	} `json:"retrievalResults"`
}

// Retrieve finds the top entries for a text among the datasets named; the filter holds in the store.
func (c *Client) Retrieve(ctx context.Context, text string, datasets []string, n int) ([]askceap.Entry, error) {
	var in retrieveIn
	in.Query.Text = text
	c.estimate(ctx, len(text))
	in.Config.Vector.N = n
	in.Config.Vector.Filter = map[string]any{"in": map[string]any{"key": "dataset", "value": datasets}}
	var out retrieveOut
	if err := c.call(ctx, http.MethodPost, "bedrock-agent-runtime", "/knowledgebases/"+c.KB+"/retrieve", in, &out); err != nil {
		return nil, err
	}
	entries := make([]askceap.Entry, 0, len(out.Results))
	for _, r := range out.Results {
		entries = append(entries, askceap.Entry{Text: r.Content.Text, Meta: readMeta(r.Metadata)})
	}
	return entries, nil
}

func readMeta(m map[string]any) askceap.Meta {
	str := func(k string) string { s, _ := m[k].(string); return s }
	out := askceap.Meta{Unit: str("unit"), Family: str("family"), Dataset: str("dataset"), Kind: str("kind"), WrittenAt: str("written_at"), Strength: str("strength")}
	switch v := m["version"].(type) {
	case float64:
		out.Version = int(v)
	case string:
		out.Version, _ = strconv.Atoi(v)
	}
	if list, ok := m["read"].([]any); ok {
		for _, x := range list {
			if s, ok := x.(string); ok {
				out.Read = append(out.Read, s)
			}
		}
	}
	return out
}
