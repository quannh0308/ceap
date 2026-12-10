package api

import (
	"context"
	"io/fs"
	"maps"
	"net/http"
	"time"

	"github.com/awslabs/aws-lambda-go-api-proxy/core"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/executor/ask"
	"github.com/quannh0308/ceap/services/internal/gap"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/result"
	"github.com/quannh0308/ceap/services/internal/store"
)

type Deps struct {
	Datasets  dataset.Repository
	Presigner dataset.Presigner
	Profiles  dataset.ProfileReader
	Sampler   dataset.RowSampler
	Programs  program.Store
	Templates fs.FS
	Drafter   program.Drafter

	DatasetVersions gap.DatasetVersions
	Runs            store.RunStore
	Starter         gap.Starter
	Events          gap.Publisher
	NewID           func() string
	Ask             ask.ConnectDeps
	Results         result.Deps
	Counts          ActionCounter
	Readouts        ReadoutDeps

	Now    func() time.Time
	Actor  func(context.Context) string
	Person func(context.Context) string
}

type ActionCounter interface {
	CountRunActions(ctx context.Context, runID string) (store.ActionCounts, error)
}

type Server struct {
	cfg  config.Config
	deps Deps
}

func NewServer(cfg config.Config, deps Deps) *Server {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.NewID == nil {
		deps.NewID = gap.NewRunID
	}
	if deps.Actor == nil {
		deps.Actor = readTokenSubject
	}
	if deps.Person == nil {
		deps.Person = readPersonSubject
	}
	return &Server{cfg: cfg, deps: deps}
}

func NewHandler(cfg config.Config, deps Deps) http.Handler {
	options := gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  writeRequestError,
		ResponseErrorHandlerFunc: writeError,
	}
	strict := gen.NewStrictHandlerWithOptions(NewServer(cfg, deps), nil, options)
	return gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{ErrorHandlerFunc: writeRequestError})
}

func (s *Server) GetHealth(_ context.Context, _ gen.GetHealthRequestObject) (gen.GetHealthResponseObject, error) {
	return gen.GetHealth200JSONResponse{
		Status:  gen.HealthStatusOk,
		Stage:   s.cfg.Stage,
		Version: s.cfg.Version,
	}, nil
}

func (s *Server) PostDatasets(ctx context.Context, req gen.PostDatasetsRequestObject) (gen.PostDatasetsResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	reg := dataset.Registration{ID: req.Body.Id, Format: dataset.Format(req.Body.Format), FileName: req.Body.FileName}
	d, upload, err := dataset.RegisterDataset(ctx, s.deps.Datasets, s.deps.Presigner, reg, s.deps.Now())
	if err != nil {
		return nil, err
	}
	return gen.PostDatasets201JSONResponse{
		Id:      d.ID,
		Version: d.Version,
		Status:  gen.DatasetStatus(d.Status),
		Upload:  gen.PresignedPost{Url: upload.URL, Fields: upload.Fields, ExpiresAt: upload.ExpiresAt},
	}, nil
}

func (s *Server) GetDataset(ctx context.Context, req gen.GetDatasetRequestObject) (gen.GetDatasetResponseObject, error) {
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	return gen.GetDataset200JSONResponse(convertDataset(d)), nil
}

func (s *Server) GetDatasetProfile(ctx context.Context, req gen.GetDatasetProfileRequestObject) (gen.GetDatasetProfileResponseObject, error) {
	d, columns, err := dataset.ReadDatasetProfile(ctx, s.deps.Datasets, s.deps.Profiles, req.Id)
	if err != nil {
		return nil, err
	}
	out := make([]gen.ColumnProfile, len(columns))
	for i, c := range columns {
		out[i] = gen.ColumnProfile{
			Name: c.Name, Type: c.Type, RowCount: c.RowCount, NullCount: c.NullCount,
			NonNullCount: c.NonNullCount, DistinctCount: c.DistinctCount,
			Min: c.Min, Max: c.Max, Mean: c.Mean, Masked: c.Masked,
		}
		if !c.Masked {
			top := make([]gen.TopValue, len(c.TopValues))
			for j, v := range c.TopValues {
				top[j] = gen.TopValue{Value: v.Value, Count: v.Count}
			}
			out[i].TopValues = &top
		}
	}
	return gen.GetDatasetProfile200JSONResponse{Id: d.ID, Version: d.Version, Columns: out}, nil
}

func (s *Server) PatchDatasetSchema(ctx context.Context, req gen.PatchDatasetSchemaRequestObject) (gen.PatchDatasetSchemaResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	c := dataset.Confirmation{
		ID: req.Id, Version: req.Body.Version, EntityKey: req.Body.EntityKey, TimeColumn: req.Body.TimeColumn,
		PIIColumns: req.Body.PiiColumns, Meanings: map[string]string{},
	}
	if req.Body.Meanings != nil {
		c.Meanings = *req.Body.Meanings
	}
	schema, err := dataset.ConfirmSchema(ctx, s.deps.Datasets, s.deps.Profiles, c, s.deps.Actor(ctx), s.deps.Now())
	if err != nil {
		return nil, err
	}
	return gen.PatchDatasetSchema200JSONResponse(convertSchema(schema)), nil
}

func readTokenSubject(ctx context.Context) string {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	return rc.Authorizer.JWT.Claims["sub"]
}

func readPersonSubject(ctx context.Context) string {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	return pickPerson(rc.Authorizer.JWT.Claims)
}

func pickPerson(claims map[string]string) string {
	use := claims["token_use"]
	if use != "id" && use != "access" {
		return ""
	}
	if claims["username"] == "" && claims["cognito:username"] == "" {
		return ""
	}
	return claims["sub"]
}

func convertDataset(d dataset.Dataset) gen.Dataset {
	var reason *string
	if d.Reason != "" {
		reason = &d.Reason
	}
	return gen.Dataset{
		Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), Table: d.Table,
		RowCount: d.RowCount, ColumnCount: d.ColumnCount, Reason: reason, Schema: convertSchema(d.Schema),
	}
}

func convertSchema(s dataset.Schema) gen.Schema {
	toPointer := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	copyList := func(v []string) []string { return append([]string{}, v...) }
	out := gen.Schema{
		Status: gen.SchemaStatus(s.Status), Source: toPointer(s.Source), EntityKey: copyList(s.EntityKey), TimeColumn: toPointer(s.TimeColumn),
		PiiColumns: copyList(s.PIIColumns), Meanings: map[string]string{}, Reasons: copyList(s.Reasons),
		SuggestedKey: copyList(s.SuggestedKey), ConfirmedBy: toPointer(s.ConfirmedBy),
	}
	maps.Copy(out.Meanings, s.Meanings)
	if s.Status == "" {
		out.Status = gen.SchemaStatus(dataset.SchemaNone)
	}
	if !s.ConfirmedAt.IsZero() {
		at := s.ConfirmedAt.UTC()
		out.ConfirmedAt = &at
	}
	return out
}
