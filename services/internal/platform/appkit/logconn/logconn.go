// Package logconn is the log connector app: it names one logs source and hands the run to the platform log job.
// It lists no file, holds no S3 right and writes nowhere.
package logconn

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	AppID     = "log-connector"
	SourceKey = "source"
)

var ErrNoSource = errors.New("the log connector has no source in its config")

// Pull answers every run with handoff and the source chosen at install.
func Pull(_ context.Context, req app.ConnectorRequest) (app.ChannelReply, error) {
	src := req.Config[SourceKey]
	if src == "" {
		return appkit.FailReply(ErrNoSource), nil
	}
	body, err := json.Marshal(map[string]string{"source": src})
	if err != nil {
		return appkit.FailReply(err), nil
	}
	return app.ChannelReply{Contract: app.Contract, Status: app.StatusHandoff, Result: body}, nil
}
