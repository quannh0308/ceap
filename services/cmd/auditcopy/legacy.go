package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type item = map[string]types.AttributeValue

func readS(it item, name string) string {
	if v, ok := it[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func readTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// legacyEntries turns one stored item of an older history into audit entries, marked as from before the audit trail.
func legacyEntries(it item) []audit.Entry {
	pk := readS(it, "pk")
	switch {
	case strings.HasPrefix(pk, "PROPOSAL#") && readS(it, "body") != "":
		return proposalEntries(pk, readS(it, "body"))
	case strings.HasPrefix(pk, "PROGRAM#") && strings.HasPrefix(readS(it, "sk"), "RUN#") && readS(it, "approvedBy") != "":
		return runEntries(it)
	case strings.HasPrefix(pk, "BRAIN#") && readS(it, "sk") == "LATEST":
		return championEntries(strings.TrimPrefix(pk, "BRAIN#"), readS(it, "body"))
	case strings.HasPrefix(pk, audit.Prefix) && strings.HasPrefix(readS(it, "sk"), "AT#"):
		return oldAuditEntries(it)
	}
	return nil
}

func proposalEntries(pk, body string) []audit.Entry {
	family, goal, _ := strings.Cut(strings.TrimPrefix(pk, "PROPOSAL#"), "#")
	var r brief.Record
	if json.Unmarshal([]byte(body), &r) != nil {
		return nil
	}
	out := []audit.Entry{}
	for i := range r.Decisions {
		d := &r.Decisions[i]
		obj := audit.Object{Kind: "proposal", ID: family + "/" + goal, Label: goal, To: "/data/" + family + "/proposals"}
		if len(d.Started) > 0 {
			obj.Program = home.ProgramID(d.Started[0], family)
		}
		out = append(out, legacy(d.At, pk+"#"+string(rune('a'+i)), d.Actor, d.Decision, d.Decision+" the proposal "+goal, d.Note, obj))
	}
	return out
}

func runEntries(it item) []audit.Entry {
	run, prog := readS(it, "runId"), readS(it, "programId")
	verb, text := "approve_run", "Approved the live run "+run+" of "+prog
	if readS(it, "status") == "rejected" {
		verb, text = "reject_run", "Rejected the live run "+run+" of "+prog
	}
	obj := audit.Object{Kind: "run", ID: run, Label: prog, To: "/runs/" + run, Program: prog}
	return []audit.Entry{legacy(readTime(readS(it, "approvedAt")), "RUN#"+run, readS(it, "approvedBy"), verb, text, "", obj)}
}

func championEntries(family, body string) []audit.Entry {
	var st brain.State
	if json.Unmarshal([]byte(body), &st) != nil {
		return nil
	}
	out := []audit.Entry{}
	for i := range st.Models {
		m := &st.Models[i]
		if m.State != "champion" {
			continue
		}
		at := readTime(m.TrainedAt)
		obj := audit.Object{Kind: "model", ID: m.Name + "@" + family, Label: m.Name, To: "/data/" + family + "/brain"}
		e := legacy(at, "BRAIN#"+family+"#"+m.Name+"#"+m.TrainedAt, "ceap", "promote", "Made "+m.Name+" the champion on "+family+" (learn run)", "", obj)
		e.ActorKind = audit.ActorCEAP
		out = append(out, e)
	}
	return out
}

func oldAuditEntries(it item) []audit.Entry {
	at := readTime(readS(it, "at"))
	obj := audit.Object{Kind: "app", ID: readS(it, "target"), Label: readS(it, "target")}
	return []audit.Entry{legacy(at, readS(it, "sk"), readS(it, "actor"), readS(it, "action"), readS(it, "action")+" "+readS(it, "target"), "", obj)}
}

func legacy(at time.Time, source, actor, verb, text, note string, obj audit.Object) audit.Entry {
	kind := audit.ActorPerson
	if actor == "agent" {
		kind = audit.ActorAgent
	}
	return audit.Entry{ID: audit.LegacyID(at, source), At: at, Actor: actor, ActorKind: kind, Verb: verb, Text: text + " (from before the audit trail)",
		Note: note, Object: obj, Legacy: true}
}
