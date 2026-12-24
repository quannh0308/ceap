package main

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

func TestTheGateHoldsTheStageLimit(t *testing.T) {
	g := newGate(&dynamodb.Client{}, "t", 20, 0)
	if g.Limits.StageGlueUSD != 20 || g.Limits.NewID() == "" || g.Costs == nil {
		t.Fatalf("gate %+v", g)
	}
}
