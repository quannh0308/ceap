package githubroute

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	AppID         = "github-route"
	TokenKey      = "token"
	DefaultAPIURL = "https://api.github.com"
	labelPrefix   = "ceap:"
)

var (
	ErrNoRepo   = errors.New("the config names no repository as owner/repo")
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
)

type Deps struct {
	HTTP    *http.Client
	Secrets appkit.SecretReader
	Stage   string
	APIURL  string
}

type issue struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
}

func RouteGap(ctx context.Context, deps Deps, req app.ChannelRequest) (app.ChannelReply, error) {
	repo := req.Config["repo"]
	if !repoPattern.MatchString(repo) {
		return appkit.FailReply(ErrNoRepo), nil
	}
	token, err := deps.Secrets.GetSecret(ctx, appkit.SecretName(deps.Stage, AppID, TokenKey))
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("read github token: %w", err)
	}
	c := client{deps: deps, token: string(token), repo: repo}
	label := labelPrefix + req.ActionID
	var found []issue
	if err := c.call(ctx, http.MethodGet, "/issues?state=all&labels="+url.QueryEscape(label), nil, &found); err != nil {
		return appkit.SettleError(err)
	}
	if len(found) > 0 {
		return appkit.SentReply(map[string]any{"number": found[0].Number, "url": found[0].HTMLURL, "existing": true})
	}
	var created issue
	if err := c.call(ctx, http.MethodPost, "/issues", buildIssue(req, label), &created); err != nil {
		return appkit.SettleError(err)
	}
	return appkit.SentReply(map[string]any{"number": created.Number, "url": created.HTMLURL, "existing": false})
}

func buildIssue(req app.ChannelRequest, label string) map[string]any {
	title := fmt.Sprintf("CEAP gap in %v: %v", req.Gap["programId"], req.Gap["subject"])
	body := fmt.Sprintf("Program: %v\nRun: %v\nSubject: %v\nField: %v\nDetail: %v\nAction: %s\n",
		req.Gap["programId"], req.Gap["runId"], req.Gap["subject"], req.Gap["field"], req.Gap["value"], req.ActionID)
	return map[string]any{"title": title, "body": body, "labels": []string{"ceap", label}}
}

type client struct {
	deps  Deps
	token string
	repo  string
}

func (c client) call(ctx context.Context, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return fmt.Errorf("encode github request: %w", err)
		}
	}
	r, err := http.NewRequestWithContext(ctx, method, c.deps.APIURL+"/repos/"+c.repo+path, &body)
	if err != nil {
		return fmt.Errorf("build github request: %w", err)
	}
	r.Header.Set("Accept", "application/vnd.github+json")
	r.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.deps.HTTP.Do(r)
	if err != nil {
		return fmt.Errorf("call github: %w: %w", app.ErrTransient, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := appkit.CheckStatus(resp, method+" "+path); err != nil {
		return err
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode github reply: %w", err)
	}
	return nil
}
