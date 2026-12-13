package agent

import (
	"errors"
	"strings"
	"testing"
)

func TestReadItem(t *testing.T) {
	cases := []struct {
		name, body, id, kind, subject string
		err                           error
	}{
		{"failed execution", `{"source":"aws.states","detail-type":"Step Functions Execution Status Change","detail":{"name":"R1","status":"FAILED","input":"{\"programId\":\"catalog-fill\",\"mode\":\"dry_run\"}","error":"States.TaskFailed","cause":"gap SQL failed"}}`, "run-R1", "RunFailed", "catalog-fill", nil},
		{"bus item", `{"source":"ceap","detail-type":"ConnectionDisabled","detail":{"itemId":"conn-p1","subject":"p1","detail":"webhook test failed"}}`, "conn-p1", "ConnectionDisabled", "p1", nil},
		{"other event", `{"source":"ceap","detail-type":"RunStarted","detail":{}}`, "", "", "", ErrNotAnItem},
		{"bus item without id", `{"source":"ceap","detail-type":"InstallFailed","detail":{}}`, "", "", "", ErrNotAnItem},
		{"execution without name", `{"source":"aws.states","detail":{}}`, "", "", "", ErrNotAnItem},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ReadItem([]byte(c.body))
			if !errors.Is(err, c.err) || got.ID != c.id || got.Kind != c.kind || got.Subject != c.subject {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
	if _, err := ReadItem([]byte("nope")); err == nil {
		t.Fatal("want error")
	}
}

func TestReadItemDescribesTheExecution(t *testing.T) {
	got, _ := ReadItem([]byte(`{"source":"aws.states","detail":{"name":"R1","status":"TIMED_OUT","input":"{\"programId\":\"p\",\"mode\":\"dry_run\"}"}}`))
	if !strings.Contains(got.Detail, "Run R1 (dry run) of program p ended TIMED_OUT") {
		t.Fatalf("got %s", got.Detail)
	}
}
