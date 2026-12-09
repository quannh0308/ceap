package api

import (
	"context"
	"net/http"
	"time"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
)

type Deps struct {
	Datasets  dataset.Repository
	Presigner dataset.Presigner
	Profiles  dataset.ProfileReader
	Now       func() time.Time
}

type Server struct {
	cfg  config.Config
	deps Deps
}

func NewServer(cfg config.Config, deps Deps) *Server {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &Server{cfg: cfg, deps: deps}
}

func NewHandler(cfg config.Config, deps Deps) http.Handler {
	options := gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  writeRequestError,
		ResponseErrorHandlerFunc: writeError,
	}
	return gen.Handler(gen.NewStrictHandlerWithOptions(NewServer(cfg, deps), nil, options))
}

func (s *Server) GetHealth(_ context.Context, _ gen.GetHealthRequestObject) (gen.GetHealthResponseObject, error) {
	return gen.GetHealth200JSONResponse{
		Status:  gen.Ok,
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
		top := make([]gen.TopValue, len(c.TopValues))
		for j, v := range c.TopValues {
			top[j] = gen.TopValue{Value: v.Value, Count: v.Count}
		}
		out[i] = gen.ColumnProfile{
			Name: c.Name, Type: c.Type, RowCount: c.RowCount, NullCount: c.NullCount,
			NonNullCount: c.NonNullCount, DistinctCount: c.DistinctCount,
			Min: c.Min, Max: c.Max, Mean: c.Mean, TopValues: top,
		}
	}
	return gen.GetDatasetProfile200JSONResponse{Id: d.ID, Version: d.Version, Columns: out}, nil
}

func convertDataset(d dataset.Dataset) gen.Dataset {
	var reason *string
	if d.Reason != "" {
		reason = &d.Reason
	}
	return gen.Dataset{
		Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), Table: d.Table,
		RowCount: d.RowCount, ColumnCount: d.ColumnCount, Reason: reason,
	}
}
