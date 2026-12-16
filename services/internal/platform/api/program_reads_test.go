package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const ordersSpecJoiningPaysim = "dataset: olist_orders\njoins:\n  fraud: paysim\n"

func TestAProgramThatReadsAnotherUnitsDatasetNeedsAUseGrant(t *testing.T) {
	cases := []struct {
		name  string
		grant *org.Grant
		sql   string
		field string
	}{
		{"no grant", nil, "SELECT order_id FROM {{dataset}}", "joins.fraud"},
		{"read grant", &org.Grant{Level: "read"}, "SELECT order_id FROM {{dataset}}", "joins.fraud"},
		{"use grant", &org.Grant{Level: "use"}, "SELECT order_id FROM {{dataset}}", ""},
		{"use grant, hashed join", &org.Grant{Level: "use"}, "SELECT o.order_id FROM {{dataset}} o JOIN {{dataset:fraud}} f ON f.email__h = o.email__h", "joins.fraud"},
		{"joinHashed grant, hashed join", &org.Grant{Level: "use", JoinHashed: true}, "SELECT 1 FROM {{dataset:fraud}} f JOIN {{dataset}} o ON f.email__h = o.email__h", ""},
	}
	for _, c := range cases {
		r := newReachRig(org.ModeOn, "customer_id")
		if c.grant != nil {
			g := *c.grant
			g.Kind, g.ID, g.Unit = "dataset", "paysim", "u_orders"
			r.mem.Grants = []org.Grant{g}
		}
		err := checkProgramReads(r.as("tuan"), access.ReachOf(r.as("tuan")), ordersSpecJoiningPaysim, c.sql)
		var fe *dataset.FieldError
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%s: err = %v", c.name, err)
		case c.field != "" && (!errors.As(err, &fe) || fe.Field != c.field):
			t.Errorf("%s: err = %v, want a field error on %s", c.name, err, c.field)
		}
	}
}

func TestAProgramOfItsOwnUnitReadsOnAnyKeyAndModeLogOnlyLogs(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	spec := "dataset: olist_orders\njoins:\n  people: olist_customers\n"
	if err := checkProgramReads(r.as("tuan"), access.ReachOf(r.as("tuan")), spec, "SELECT 1 FROM {{dataset:people}} p WHERE p.email__h IS NOT NULL"); err != nil {
		t.Fatalf("own unit: %v", err)
	}
	r = newReachRig(org.ModeLog, "customer_id")
	if err := checkProgramReads(r.as("tuan"), access.ReachOf(r.as("tuan")), ordersSpecJoiningPaysim, "SELECT 1"); err != nil || !strings.Contains(r.log.String(), `"operation":"program_reads"`) {
		t.Fatalf("mode log: %v %s", err, r.log.String())
	}
}

type oneProgram struct {
	program.Store
	v program.Version
}

func (o oneProgram) GetLatestProgram(context.Context, string) (program.Version, error) {
	return o.v, nil
}

func (o oneProgram) GetProgramVersion(_ context.Context, _ string, n int) (program.Version, error) {
	v := o.v
	v.Version = n
	return v, nil
}

func TestARunStartChecksTheReadsAgainWithTheProgramsUnit(t *testing.T) {
	r := newReachRig(org.ModeOn, "customer_id")
	r.srv.deps.Programs = oneProgram{v: program.Version{ID: "orders-program", SpecYAML: ordersSpecJoiningPaysim, GapsSQL: "SELECT 1"}}
	if err := r.srv.StartScheduledRun(context.Background(), "orders-program"); !strings.Contains(err.Error(), "without a use grant") {
		t.Fatalf("an expired grant still starts: %v", err)
	}
	r = newReachRig(org.ModeOn, "customer_id")
	r.srv.deps.Programs = oneProgram{v: program.Version{ID: "orders-program", SpecYAML: ordersSpecJoiningPaysim, GapsSQL: "SELECT 1"}}
	r.mem.Grants = []org.Grant{{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "use"}}
	if err := r.srv.checkRunReads(context.Background(), "orders-program", 2); err != nil {
		t.Fatalf("with a use grant: %v", err)
	}
}
