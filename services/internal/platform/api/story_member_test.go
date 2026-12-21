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

// With no network log uploaded, no Telco table has a shape of its own; the subscribers who churned still tell the story.
func TestTheSubscribersTellTheStoryWhenNoTelcoTableHasAShape(t *testing.T) {
	sessions := business.Table{Dataset: "telco_sessions", Version: 5, Rows: 200_000, Time: "start_time", Columns: []dataset.ColumnProfile{
		{Name: "session_id", Type: "string", DistinctCount: 200_000}, {Name: "subscriber_id", Type: "string", DistinctCount: 5000},
		{Name: "cell_id", Type: "string", DistinctCount: 40}, {Name: "start_time", Type: "timestamp", DistinctCount: 199_000},
		{Name: "data_mb", Type: "double", DistinctCount: 9000}}}
	subscribers := business.Table{Dataset: "telco_subscribers", Version: 5, Rows: 5000, Time: "signup_date", Columns: []dataset.ColumnProfile{
		{Name: "subscriber_id", Type: "string", DistinctCount: 5000}, {Name: "plan", Type: "string", DistinctCount: 3},
		{Name: "signup_date", Type: "timestamp", DistinctCount: 894}, {Name: "churn_date", Type: "timestamp", DistinctCount: 380},
		{Name: "churned", Type: "bigint", DistinctCount: 2}}}
	f := home.Family{ID: "telco_subscribers", Members: []home.Member{{Table: sessions}, {Table: subscribers}}}
	p, ok, err := (&Server{}).storyMember(context.Background(), f)
	if err != nil || !ok || p.Dataset != "telco_subscribers" || p.Shape != cube.ShapeSnapshot || p.Outcome != "churned" || p.TenureFrom != "signup_date" {
		t.Fatalf("story member %+v %v %v", p, ok, err)
	}
}
