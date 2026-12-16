package api

import (
	"context"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var decisionWords = map[string]string{brief.DecideAccept: "Accepted", brief.DecideEdit: "Edited", brief.DecideReject: "Rejected"}

// recordDecision writes the audit entry of a proposal decision, with the pins of its memo when one exists.
func (s *Server) recordDecision(ctx context.Context, family string, p *brief.Proposal, d brief.Decision) error {
	text := decisionWords[d.Decision] + " the proposal \"" + p.Goal.Title + "\""
	if len(d.Titles) > 0 {
		text += "; started " + strings.Join(d.Titles, ", ")
	}
	obj := audit.Object{Kind: "proposal", ID: family + "/" + p.Goal.ID, Label: p.Goal.Title, To: "/data/" + family + "/proposals"}
	if len(d.Started) > 0 {
		obj.Program = home.ProgramID(d.Started[0], family)
	}
	return s.record(ctx, audit.Entry{Verb: d.Decision, Text: text, Note: d.Note, Object: obj, Pins: s.memoPinsOf(ctx, memo.Source{Kind: "goal", Family: family, ID: p.Goal.ID})})
}

func (s *Server) memoPinsOf(ctx context.Context, src memo.Source) []string {
	row, err := s.findMemo(ctx, memoID(src))
	if err != nil {
		return nil
	}
	m, err := s.readMemoVersion(ctx, row.ID, row.Version)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(m.Numbers))
	for _, n := range m.Numbers {
		out = append(out, n.Pin)
	}
	return out
}

// recordStart writes the audit entry of an action start, with the pin of its count.
func (s *Server) recordStart(ctx context.Context, f home.Family, a home.Action, countPin string) error {
	pins := []string{}
	if countPin != "" {
		pins = append(pins, countPin)
	}
	return s.record(ctx, audit.Entry{Verb: "start", Text: "Started \"" + a.Title + "\" on " + home.FormatCount(a.Count) + " " + a.Unit, Pins: pins,
		Object: audit.Object{Kind: "action", ID: f.ID + "/" + a.ID, Label: a.Title, To: "/data/" + f.ID + "/actions", Program: a.ProgramID}})
}

// recordRunDecision writes the audit entry of a live run approval or rejection.
func (s *Server) recordRunDecision(ctx context.Context, runID, programID, decision string) error {
	verb, text := "approve_run", "Approved the live run "+runID+" of "+programID
	if decision == "reject" {
		verb, text = "reject_run", "Rejected the live run "+runID+" of "+programID
	}
	return s.record(ctx, audit.Entry{Verb: verb, Text: text, Object: audit.Object{Kind: "run", ID: runID, Label: programID, To: "/runs/" + runID, Program: programID}})
}
