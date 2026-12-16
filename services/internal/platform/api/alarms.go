package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type AlarmReader interface {
	ListFiringAlarms(ctx context.Context) ([]obs.FiringAlarm, error)
}

func (s *Server) ListAlarms(ctx context.Context, _ gen.ListAlarmsRequestObject) (gen.ListAlarmsResponseObject, error) {
	items := []gen.Alarm{}
	if s.deps.Alarms == nil {
		return gen.ListAlarms200JSONResponse{Items: items}, nil
	}
	firing, err := s.deps.Alarms.ListFiringAlarms(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range firing {
		items = append(items, gen.Alarm{Name: a.Name, Description: a.Description, Since: a.Since})
	}
	return gen.ListAlarms200JSONResponse{Items: items}, nil
}
