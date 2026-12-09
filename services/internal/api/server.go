package api

import (
	"context"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/config"
)

type Server struct {
	cfg config.Config
}

func NewServer(cfg config.Config) *Server {
	return &Server{cfg: cfg}
}

func NewHandler(cfg config.Config) http.Handler {
	return gen.Handler(gen.NewStrictHandler(NewServer(cfg), nil))
}

func (s *Server) GetHealth(_ context.Context, _ gen.GetHealthRequestObject) (gen.GetHealthResponseObject, error) {
	return gen.GetHealth200JSONResponse{
		Status:  gen.Ok,
		Stage:   s.cfg.Stage,
		Version: s.cfg.Version,
	}, nil
}
