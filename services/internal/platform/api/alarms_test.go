package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type stubAlarms struct {
	firing []obs.FiringAlarm
	err    error
}

func (s stubAlarms) ListFiringAlarms(context.Context) ([]obs.FiringAlarm, error) {
	return s.firing, s.err
}

func TestListAlarms(t *testing.T) {
	since := time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name  string
		deps  Deps
		items int
		err   bool
	}{
		{"no alarm reader", Deps{}, 0, false},
		{"one firing", Deps{Alarms: stubAlarms{firing: []obs.FiringAlarm{{Name: "ceap-dev-slo-latency", Description: "slow", Since: since}}}}, 1, false},
		{"read fails", Deps{Alarms: stubAlarms{err: errors.New("boom")}}, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NewServer(config.Config{Stage: "dev"}, c.deps).ListAlarms(context.Background(), gen.ListAlarmsRequestObject{})
			if c.err {
				if err == nil {
					t.Fatal("want an error")
				}
				return
			}
			list := got.(gen.ListAlarms200JSONResponse)
			if err != nil || len(list.Items) != c.items || list.Items == nil {
				t.Fatalf("alarms %+v, err %v", got, err)
			}
		})
	}
}
