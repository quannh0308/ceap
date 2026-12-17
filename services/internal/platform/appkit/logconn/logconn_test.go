package logconn

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

func TestPullHandsOffTheSourceOnly(t *testing.T) {
	reply, err := Pull(context.Background(), app.ConnectorRequest{RunID: "r1", Config: map[string]string{"source": "hdfs_v1", "format": "auto"}})
	if err != nil || reply.Status != app.StatusHandoff {
		t.Fatalf("got %+v, %v", reply, err)
	}
	var body map[string]any
	if err := json.Unmarshal(reply.Result, &body); err != nil || len(body) != 1 || body["source"] != "hdfs_v1" {
		t.Fatalf("result %s", reply.Result)
	}
}

func TestPullFailsWithoutASource(t *testing.T) {
	reply, _ := Pull(context.Background(), app.ConnectorRequest{RunID: "r1", Config: map[string]string{}})
	if reply.Status != app.StatusFailed {
		t.Fatalf("got %+v", reply)
	}
}
