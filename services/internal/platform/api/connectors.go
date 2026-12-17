package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type ConnectorRegistry interface {
	app.ConnectorStore
	PutConnector(ctx context.Context, link app.ConnectorLink) error
	DeleteConnector(ctx context.Context, datasetID, appID string) error
	ListConnectors(ctx context.Context, datasetID string) ([]app.ConnectorLink, error)
	ListAppConnectors(ctx context.Context, appID string) ([]app.ConnectorLink, error)
}

type ConnectorScheduler interface {
	PutConnectorSchedule(ctx context.Context, link *app.ConnectorLink) error
	DeleteConnectorSchedule(ctx context.Context, name string) error
}

type ConnectorDeps struct {
	Registry  ConnectorRegistry
	Schedules ConnectorScheduler
	Run       app.ConnectorDeps
	Runs      app.RunStore
	Queue     app.WorkQueue
}

func (s *Server) EnableConnector(ctx context.Context, req gen.EnableConnectorRequestObject) (gen.EnableConnectorResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	if err := s.checkConnectorCall(req.Id, req.DatasetId); err != nil {
		return nil, err
	}
	person := s.deps.Person(ctx)
	if person == "" {
		return nil, dataset.ErrNoActor
	}
	link, err := s.buildConnectorLink(ctx, req, person)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Connectors.Schedules.PutConnectorSchedule(ctx, &link); err != nil {
		return nil, err
	}
	if err := s.deps.Connectors.Registry.PutConnector(ctx, link); err != nil {
		return nil, err
	}
	return gen.EnableConnector200JSONResponse(convertConnector(&link)), nil
}

func (s *Server) checkConnectorCall(appID, datasetID string) error {
	if s.deps.Connectors.Registry == nil || s.deps.Connectors.Schedules == nil {
		return fmt.Errorf("connector %s: %w", appID, ErrRuntimeNotSupported)
	}
	if _, err := s.deps.Apps.FindApp(appID); err != nil {
		return err
	}
	return dataset.ValidateDatasetID(datasetID)
}

func (s *Server) buildConnectorLink(ctx context.Context, req gen.EnableConnectorRequestObject, person string) (app.ConnectorLink, error) {
	entry, err := s.deps.Apps.FindApp(req.Id)
	if err != nil {
		return app.ConnectorLink{}, err
	}
	name := ""
	if req.Body.Connector != nil {
		name = *req.Body.Connector
	}
	connector, ok := entry.Manifest.FindConnector(name)
	if !ok {
		return app.ConnectorLink{}, &dataset.FieldError{Field: "connector", Reason: "is not a connector of app " + req.Id}
	}
	installs, err := s.readInstalls(ctx)
	if err != nil {
		return app.ConnectorLink{}, err
	}
	in, ok := installs[req.Id]
	if !ok || in.StackName == "" {
		return app.ConnectorLink{}, fmt.Errorf("connector %s: %w", req.Id, store.ErrAppNotInstalled)
	}
	link := app.ConnectorLink{
		DatasetID: req.DatasetId, AppID: req.Id, Name: connector.Name, Schedule: connector.Schedule,
		ScheduleName: app.ConnectorScheduleName(s.cfg.Stage, req.Id, req.DatasetId),
		Target:       app.Target{Runtime: app.TargetLambda, Name: in.StackName},
		Config:       req.Body.Config, EnabledBy: person, EnabledAt: s.deps.Now().UTC(),
	}
	if link.Config == nil {
		link.Config = map[string]string{}
	}
	if err := app.CheckScheduleName(link.ScheduleName); err != nil {
		return app.ConnectorLink{}, err
	}
	if err := app.CheckConnectorConfig(&entry.Manifest, link.Config); err != nil {
		return app.ConnectorLink{}, err
	}
	if connector.Kind == app.ConnectorLogs {
		return link, s.checkLogSource(ctx, req.DatasetId, link.Config["source"])
	}
	return link, nil
}

// checkLogSource lets a logs connector name only a logs source that passed its access check, on the dataset's unit.
func (s *Server) checkLogSource(ctx context.Context, datasetID, sourceID string) error {
	if s.deps.Imports.Store == nil {
		return fmt.Errorf("logs source %s: %w", sourceID, ErrRuntimeNotSupported)
	}
	src, err := s.deps.Imports.Store.GetSource(ctx, sourceID)
	if err != nil {
		return &dataset.FieldError{Field: "config.source", Reason: "names no source: " + err.Error()}
	}
	switch {
	case src.Target != source.TargetLogs:
		return &dataset.FieldError{Field: "config.source", Reason: "source " + sourceID + " has target " + string(src.Target) + "; a log connector needs target logs"}
	case src.Check == nil || !src.Check.OK:
		return &dataset.FieldError{Field: "config.source", Reason: "source " + sourceID + " has not passed its access check; run the check first"}
	}
	if s.deps.Access == nil || src.Unit == "" {
		return nil
	}
	if unit, err := s.deps.Access.OwnerUnit(ctx, access.Object{Kind: "dataset", ID: datasetID}); err == nil && unit != "" && unit != src.Unit {
		return &dataset.FieldError{Field: "config.source", Reason: "source " + sourceID + " is on unit " + src.Unit + ", not the dataset's unit " + unit}
	}
	return nil
}

func (s *Server) DisableConnector(ctx context.Context, req gen.DisableConnectorRequestObject) (gen.DisableConnectorResponseObject, error) {
	if err := s.checkConnectorCall(req.Id, req.DatasetId); err != nil {
		return nil, err
	}
	if s.deps.Person(ctx) == "" {
		return nil, dataset.ErrNoActor
	}
	link, err := s.deps.Connectors.Registry.GetConnector(ctx, req.DatasetId, req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Connectors.Schedules.DeleteConnectorSchedule(ctx, link.ScheduleName); err != nil {
		return nil, err
	}
	if err := s.deps.Connectors.Registry.DeleteConnector(ctx, req.DatasetId, req.Id); err != nil {
		return nil, err
	}
	return gen.DisableConnector204Response{}, nil
}

func (s *Server) RunConnector(ctx context.Context, req gen.RunConnectorRequestObject) (gen.RunConnectorResponseObject, error) {
	if err := s.checkConnectorCall(req.Id, req.DatasetId); err != nil {
		return nil, err
	}
	if s.deps.Person(ctx) == "" {
		return nil, dataset.ErrNoActor
	}
	work := app.WorkDeps{Connector: s.deps.Connectors.Run, Runs: s.deps.Connectors.Runs, Queue: s.deps.Connectors.Queue}
	run, err := app.QueueConnectorRun(ctx, work, req.Id, req.DatasetId, s.deps.Now())
	if err != nil {
		return nil, err
	}
	return gen.RunConnector202JSONResponse(convertConnectorRun(&run)), nil
}

func (s *Server) GetConnectorRun(ctx context.Context, req gen.GetConnectorRunRequestObject) (gen.GetConnectorRunResponseObject, error) {
	if s.deps.Connectors.Runs == nil {
		return nil, fmt.Errorf("connector run %s: %w", req.Id, app.ErrNoQueue)
	}
	rec, err := s.deps.Connectors.Runs.GetRun(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := convertConnectorRun(&rec.ConnectorRun)
	out.StartedAt, out.EndedAt = rec.StartedAt, rec.EndedAt
	return gen.GetConnectorRun200JSONResponse(out), nil
}

func (s *Server) readConnectors(ctx context.Context, datasetID string) (*[]gen.Connector, error) {
	if s.deps.Connectors.Registry == nil {
		return nil, nil
	}
	links, err := s.deps.Connectors.Registry.ListConnectors(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	out := make([]gen.Connector, 0, len(links))
	for i := range links {
		out = append(out, convertConnector(&links[i]))
	}
	return &out, nil
}

func convertConnector(link *app.ConnectorLink) gen.Connector {
	out := gen.Connector{
		AppId: link.AppID, DatasetId: link.DatasetID, Name: link.Name, Schedule: link.Schedule, ScheduleName: link.ScheduleName,
		Config: link.Config, EnabledBy: link.EnabledBy, EnabledAt: link.EnabledAt,
	}
	if link.Last != nil {
		run := convertConnectorRun(link.Last)
		out.LastRun = &run
	}
	return out
}

func convertConnectorRun(run *app.ConnectorRun) gen.ConnectorRun {
	return gen.ConnectorRun{
		RunId: run.RunID, AppId: run.AppID, DatasetId: run.DatasetID, Version: run.Version,
		Status: gen.ConnectorRunStatus(run.Status), Reason: run.Reason, At: run.At,
	}
}
