package access_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"unicode"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// anyServer answers no method: a guard that lets a call through panics into it, which the test reads as allowed.
type anyServer struct{ gen.StrictServerInterface }

type parents map[string][]access.Object

func (p parents) ObjectsOf(_ context.Context, kind, id string) ([]access.Object, error) {
	return p[kind+"|"+id], nil
}

var isolationKinds = map[string]bool{"dataset": true, "family": true, "program": true, "model": true, "memo": true, "report": true, "pin": true, "run": true, "connector-run": true}

func isolationGuard(unit, prefix string) (g access.Guarded, ids map[string]string) {
	m, d := exampleDecider(nil)
	m.Enforce = org.ModeOn
	m.Give("care", "u_care", org.Admin)
	ids = map[string]string{"dataset": prefix + "-data", "family": prefix + "-data", "program": prefix + "-program", "model": prefix + "-model", "memo": prefix + "-memo",
		"report": prefix + "-report", "pin": prefix + "-pin", "run": prefix + "-run", "connector-run": prefix + "-connector-run"}
	for _, kind := range []string{"dataset", "program", "model", "memo", "report"} {
		m.Owners[kind+"|"+ids[kind]] = org.Owner{Kind: kind, ID: ids[kind], Unit: unit}
	}
	p := parents{"pin|" + ids["pin"]: {{Kind: "dataset", ID: ids["dataset"]}}, "run|" + ids["run"]: {{Kind: "program", ID: ids["program"]}},
		"connector-run|" + ids["connector-run"]: {{Kind: "dataset", ID: ids["dataset"]}}}
	return access.Wrap(anyServer{}, access.Config{Decider: d, Owners: m, Parents: p, Person: readPerson, Log: slog.New(slog.DiscardHandler)}), ids
}

// callGuarded calls one guard method with the path field set to id; reached says the guard let it through.
func callGuarded(g access.Guarded, method, field, id, person string) (reached bool, err error) {
	defer func() {
		if recover() != nil {
			reached = true
		}
	}()
	fn := reflect.ValueOf(g).MethodByName(method)
	req := reflect.New(fn.Type().In(1)).Elem()
	if field != "" {
		f := req.FieldByName(field)
		f.Set(reflect.ValueOf(id).Convert(f.Type()))
	}
	out := fn.Call([]reflect.Value{reflect.ValueOf(as(person)), req})
	err, _ = out[1].Interface().(error)
	return false, err
}

func objectRows() map[string][3]string {
	out := map[string][3]string{}
	for method, row := range access.Rows {
		kind, path, ok := strings.Cut(row.Object, ":path.")
		if !ok || !isolationKinds[kind] || strings.HasSuffix(path, ":create") {
			continue
		}
		r := []rune(path)
		r[0] = unicode.ToUpper(r[0])
		out[method] = [3]string{kind, string(r), row.Right}
	}
	return out
}

func TestEveryGuardMethodKeepsFraudFromOrdersAndDelivery(t *testing.T) {
	rows := objectRows()
	if len(rows) < 55 {
		t.Fatalf("only %d object rows", len(rows))
	}
	fraud, ids := isolationGuard("u_fraud", "fraud")
	for method, r := range rows {
		reached, err := callGuarded(fraud, method, r[1], ids[r[0]], "tuan")
		if reached || !errors.Is(err, org.ErrNotFound) {
			t.Errorf("%s as an Orders and delivery scientist: reached %v, %v", method, reached, err)
		}
		reached, err = callGuarded(fraud, method, r[1], ids[r[0]], "linh")
		if !reached && !admitsBodyRefusal(access.Rows[method], err) {
			t.Errorf("%s as a root admin: %v", method, err)
		}
	}
}

func TestEveryGuardMethodGivesARetailViewerTheRolesAnswer(t *testing.T) {
	retail, ids := isolationGuard("u_care", "care")
	var forbidden *org.ForbiddenError
	for method, r := range objectRows() {
		reached, err := callGuarded(retail, method, r[1], ids[r[0]], "khoa")
		switch {
		case r[2] == "read" && !reached && !admitsBodyRefusal(access.Rows[method], err):
			t.Errorf("%s (read) as a Retail viewer: %v", method, err)
		case r[2] != "read" && (reached || !errors.As(err, &forbidden)):
			t.Errorf("%s (%s) as a Retail viewer: reached %v, %v", method, r[2], reached, err)
		}
	}
}

// admitsBodyRefusal accepts a 400 on a second declared object that sits in the empty request body.
func admitsBodyRefusal(row access.Row, err error) bool {
	var field *org.FieldError
	return row.Also != "" && errors.As(err, &field)
}

func TestAlarmsAndAgentSettingsNeedARoleOnTheRoot(t *testing.T) {
	g, _ := isolationGuard("u_fraud", "fraud")
	var forbidden *org.ForbiddenError
	for _, method := range []string{"ListAlarms", "GetAgentSettings"} {
		for person, allow := range map[string]bool{"tuan": false, "khoa": false, "linh": true} {
			reached, err := callGuarded(g, method, "", "", person)
			if reached != allow || !allow && !errors.As(err, &forbidden) {
				t.Errorf("%s as %s: reached %v, %v", method, person, reached, err)
			}
		}
	}
}
