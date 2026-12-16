package main

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func TestTheStageLimitMustBeSet(t *testing.T) {
	env := map[string]string{"CEAP_DATA_JOBS_USD": "20"}
	if got := readStageLimit(func(k string) string { return env[k] }); got != 20 {
		t.Fatalf("limit %v", got)
	}
	for _, bad := range []string{"", "0", "-1", "x"} {
		env["CEAP_DATA_JOBS_USD"] = bad
		if got := readStageLimit(func(k string) string { return env[k] }); got != 0 {
			t.Fatalf("%q gave %v", bad, got)
		}
	}
	g := newGate(&dynamodb.Client{}, "t", 20)
	if g.Limits.StageGlueUSD != 20 || g.Limits.NewID() == "" || g.Costs == nil {
		t.Fatalf("gate %+v", g)
	}
}
