package api

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestTheSubscribersWhoChurnedTellTheStoryOfATelcoFamilyNotItsNetworkLog(t *testing.T) {
	network := business.Table{Dataset: "telco_network", Version: 1, Rows: 59_572, Time: "ts", Columns: []dataset.ColumnProfile{
		{Name: "ts", Type: "timestamp", DistinctCount: 50_000}, {Name: "level", Type: "string", DistinctCount: 3},
		{Name: "template_id", Type: "string", DistinctCount: 3}, {Name: "message", Type: "string", DistinctCount: 900}}}
	subscribers := business.Table{Dataset: "telco_subscribers", Version: 1, Rows: 5000, Columns: []dataset.ColumnProfile{
		{Name: "subscriber_id", Type: "string", DistinctCount: 5042}, {Name: "plan", Type: "string", DistinctCount: 3},
		{Name: "signup_date", Type: "timestamp", DistinctCount: 894}, {Name: "churned", Type: "bigint", DistinctCount: 2}}}
	if cube.Shape(network) != cube.ShapeLog {
		t.Fatalf("network shape %q", cube.Shape(network))
	}
	f := home.Family{ID: "telco_subscribers", Members: []home.Member{{Table: subscribers}, {Table: network}}}
	p, ok, err := (&Server{}).storyMember(context.Background(), f)
	if err != nil || !ok || p.Dataset != "telco_subscribers" || p.Shape != cube.ShapeSnapshot || p.Outcome != "churned" {
		t.Fatalf("story member %+v %v %v", p, ok, err)
	}
	f.Members = f.Members[1:]
	if p, _, _ := (&Server{}).storyMember(context.Background(), f); p.Shape != cube.ShapeLog {
		t.Fatalf("a log alone tells its own story: %+v", p)
	}
}
