package runner

import "testing"

func TestTheRunRecordKeepsTheOutputsTablesFactsAndReasons(t *testing.T) {
	tables, facts := outputRecord(map[string]any{
		"kept": map[string]any{"table": "ds_f__kept_r", "snapshot": "k"}, "sent": 0, "practice": true, "decision": "kept",
		"long": string(make([]byte, maxFact+1)), "rows": 12.0,
	})
	if tables["kept"] != "ds_f__kept_r" || facts["sent"] != "0" || facts["practice"] != "true" || facts["decision"] != "kept" || facts["rows"] != "12" {
		t.Fatalf("tables %v facts %v", tables, facts)
	}
	if _, ok := facts["long"]; ok {
		t.Fatal("a long value is kept as a fact")
	}
	if r := reasonsOf(nil, map[string]any{"rejectedBy": map[string]any{"rule:big": 3.0, "cooldown": 0.0}}); len(r) != 1 || r["rule:big"] != 3 {
		t.Fatalf("reasons %v", r)
	}
	if r := reasonsOf(map[string]int64{"opted_out": 2}, nil); r["opted_out"] != 2 {
		t.Fatalf("reasons %v", r)
	}
	if by := ranBy(Handler{Kind: KindGlue, Job: "ceap-dev-recipe"}, nil); by.kind != KindGlue || by.resource != "ceap-dev-recipe" {
		t.Fatalf("glue %+v", by)
	}
}
