package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"

	"github.com/quannh0308/ceap/services/internal/platform/client"
)

const (
	refreshMargin  = 5 * time.Minute
	maxMessageSize = 4 << 20
	internalError  = -32603
)

var errForwardFailed = errors.New("forward failed")

type forwarder struct {
	http    *http.Client
	url     string
	tokens  client.Tokens
	refresh func(context.Context, client.Tokens) (client.Tokens, error)
	now     func() time.Time
	log     *slog.Logger
}

func runStdio(ctx context.Context, stage string, in io.Reader, out io.Writer, log *slog.Logger) error {
	base, err := os.UserConfigDir()
	if err != nil {
		return fmt.Errorf("find config dir: %w", err)
	}
	dir := filepath.Join(base, "ceap")
	tokens, err := client.LoadTokens(dir, stage)
	if err != nil {
		return err
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return fmt.Errorf("load aws config: %w", err)
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(awsCfg), stage)
	if err != nil {
		return err
	}
	auth := cip.NewFromConfig(awsCfg)
	f := &forwarder{
		http: &http.Client{Timeout: 30 * time.Second}, url: strings.TrimRight(endpoint.APIURL, "/") + "/mcp", tokens: tokens, now: time.Now, log: log,
		refresh: func(ctx context.Context, t client.Tokens) (client.Tokens, error) {
			fresh, err := client.RefreshTokens(ctx, auth, endpoint.ClientID, t)
			if err != nil {
				return client.Tokens{}, err
			}
			return fresh, client.SaveTokens(dir, stage, fresh)
		},
	}
	return f.pump(ctx, in, out)
}

func (f *forwarder) pump(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), maxMessageSize)
	for scanner.Scan() {
		msg := bytes.TrimSpace(scanner.Bytes())
		if len(msg) == 0 {
			continue
		}
		reply := f.handleMessage(ctx, msg)
		if len(reply) == 0 {
			continue
		}
		if _, err := out.Write(append(bytes.TrimSpace(reply), '\n')); err != nil {
			return fmt.Errorf("write reply: %w", err)
		}
	}
	return scanner.Err()
}

func (f *forwarder) handleMessage(ctx context.Context, msg []byte) []byte {
	if f.now().Add(refreshMargin).After(f.tokens.ExpiresAt) {
		fresh, err := f.refresh(ctx, f.tokens)
		if err != nil {
			f.log.ErrorContext(ctx, "token refresh failed", "error", err)
			return buildErrorReply(msg, "the token could not be refreshed; run ceap login")
		}
		f.tokens = fresh
	}
	reply, err := forwardMessage(ctx, f.http, f.url, f.tokens, msg)
	if err != nil {
		f.log.ErrorContext(ctx, "forward failed", "error", err)
		return buildErrorReply(msg, err.Error())
	}
	return reply
}

func forwardMessage(ctx context.Context, c *http.Client, url string, tok client.Tokens, msg []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(msg))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok.IDToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("post %s: %w", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessageSize))
	if err != nil {
		return nil, fmt.Errorf("read reply: %w", err)
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%w: status %d: %s", errForwardFailed, resp.StatusCode, bytes.TrimSpace(body))
	}
	return body, nil
}

func buildErrorReply(msg []byte, text string) []byte {
	var head struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(msg, &head); err != nil || len(head.ID) == 0 {
		return nil
	}
	reply, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": head.ID, "error": map[string]any{"code": internalError, "message": text},
	})
	return reply
}
