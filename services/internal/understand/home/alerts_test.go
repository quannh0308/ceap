package home

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func scoredFamily(table string, cols ...string) Facts {
	t := business.Table{Dataset: table, Version: 2, Rows: 1000}
	for _, c := range cols {
		t.Columns = append(t.Columns, dataset.ColumnProfile{Name: c, Type: "double"})
	}
	f := Family{ID: table, Members: []Member{{Table: t}}, Nouns: map[string]string{table: "payment"},
		Labels: []business.Label{{Dataset: table, Column: "is_fraud", Positive: "1", Positives: 700, Rows: 1000}}}
	return Facts{Family: f, Accepted: map[string]bool{"label-" + table + "-is_fraud": true}, Alerts: map[string]int64{"label-" + table + "-is_fraud": 5}}
}

func TestAPassedOutcomeOffersTheFraudCheckAppOnlyOnPaysimShapedPayments(t *testing.T) {
	paysim := alertActions(scoredFamily("paysim_full", "type", "amount", "oldbalance_org", "newbalance_orig", "oldbalance_dest", "newbalance_dest", "is_fraud"))
	if len(paysim) != 1 || paysim[0].Title != "Hold risky payments with the Fraud check app" || paysim[0].Link != "/apps/fraud-check" {
		t.Fatalf("paysim %+v", paysim)
	}
	card := alertActions(scoredFamily("card_history", "amount", "mcc", "is_fraud"))
	if len(card) != 1 || card[0].Title != "Start a program on the 5 payments with the alert flag" || card[0].Kind != KindProgram {
		t.Fatalf("card %+v", card)
	}
	none := scoredFamily("card_history", "amount")
	none.Alerts = nil
	if len(alertActions(none)) != 0 {
		t.Fatal("no scores, no next action")
	}
}

func TestAnAcceptedOutcomeWhoseModelFailedReadsAsStopped(t *testing.T) {
	x := scoredFamily("paysim_full", "amount", "is_fraud")
	x.Alerts = nil
	x.Failed = map[string]string{"label-paysim_full-is_fraud": "too good to be true"}
	got := labelActions(x)
	if len(got) != 1 || got[0].State != StateBlocked || got[0].Blocked == "" || !strings.Contains(got[0].Why, "Stopped: the last model failed its checks (too good to be true)") {
		t.Fatalf("a failed champion is no running action: %+v", got)
	}
}

func TestALogThatRepeatsOneWindowAsksFirstToRemoveTheExtraCopies(t *testing.T) {
	x := scoredFamily("hdfs_1b", "level")
	x.Accepted, x.Alerts, x.Copies, x.Days = nil, nil, 9, 10.6
	got := SuggestActions(x)
	if len(got) == 0 || got[0].ID != ActionCopies || got[0].Title != "Remove the 8 extra copies before you read any count" || got[0].State != StateBlocked || got[0].Rank != 1 {
		t.Fatalf("the copies step leads: %+v", got[0])
	}
}
