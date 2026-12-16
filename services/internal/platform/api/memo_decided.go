package api

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
)

const decisionScan = 3

var (
	memoVerbs     = []string{"approve_memo", "reject_memo"}
	proposalVerbs = []string{"accept", "edit", "reject"}
	legacyText    = regexp.MustCompile(`^(accept|edit|reject|install|uninstall|enable|disable) (the proposal |app:)(.+?)( \(from before the audit trail\))?$`)
	legacyVerbs   = map[string]string{"accept": "Accepted", "edit": "Edited", "reject": "Rejected", "install": "Installed", "uninstall": "Uninstalled", "enable": "Turned on", "disable": "Turned off"}
)

// readDecisions finds, in the newest audit pages, the newest decision on each memo: on the memo itself or on the proposal it is about.
func (s *Server) readDecisions(ctx context.Context) map[string]audit.Entry {
	out := map[string]audit.Entry{}
	if s.deps.Trail == nil {
		return out
	}
	before := ""
	for range decisionScan {
		entries, next, err := s.trail().List(ctx, before, audit.MaxPage)
		if err != nil {
			return out
		}
		for i := range entries {
			id := decidedMemo(&entries[i])
			if _, seen := out[id]; id != "" && !seen {
				out[id] = entries[i]
			}
		}
		if next == "" {
			return out
		}
		before = next
	}
	return out
}

func decidedMemo(e *audit.Entry) string {
	switch {
	case e.Object.Kind == "memo" && slices.Contains(memoVerbs, e.Verb):
		return e.Object.ID
	case e.Object.Kind == "proposal" && slices.Contains(proposalVerbs, e.Verb):
		family, goal, ok := strings.Cut(e.Object.ID, "/")
		if ok {
			return memoID(memo.Source{Kind: "goal", Family: family, ID: goal})
		}
	}
	return ""
}

// decidedOf words a decision entry for the memo page, with the memo version that was newest when it was made.
func (s *Server) decidedOf(ctx context.Context, m memo.Memo, versions int, e audit.Entry) *memo.Decided {
	d := &memo.Decided{Verb: e.Verb, Text: strings.TrimSuffix(describeEntry(&e), ": "+m.Title), At: e.At, Who: s.personName(ctx, &e), Entry: e.ID, Version: 1}
	for v := versions; v >= 1; v-- {
		if old, err := s.readMemoVersion(ctx, m.ID, v); err == nil && !old.FrozenAt.After(e.At) {
			d.Version = v
			break
		}
	}
	if d.Who == "" {
		d.Who = map[string]string{audit.ActorCEAP: "CEAP", audit.ActorAgent: "the operations agent"}[e.ActorKind]
	}
	return d
}

// personName is the email of the person behind an entry, read once per Lambda instance; "" when CEAP cannot read it.
func (s *Server) personName(ctx context.Context, e *audit.Entry) string {
	if e.ActorKind != audit.ActorPerson || e.Actor == "" || s.deps.Names == nil {
		return ""
	}
	if v, ok := s.names.Load(e.Actor); ok {
		return v.(string)
	}
	email, err := s.deps.Names.LookupEmail(ctx, e.Actor)
	if err != nil {
		return ""
	}
	s.names.Store(e.Actor, email)
	return email
}

// describeEntry words an entry the way the new entries read; older entries copied in said "edit the proposal some-goal".
func describeEntry(e *audit.Entry) string {
	m := legacyText.FindStringSubmatch(e.Text)
	if !e.Legacy || m == nil {
		return e.Text
	}
	name := m[3]
	if m[2] == "app:" {
		return legacyVerbs[m[1]] + " the app " + name + m[4]
	}
	name = strings.ReplaceAll(strings.TrimPrefix(name, "goal-"), "-", " ")
	return legacyVerbs[m[1]] + " the proposal \"" + strings.ToUpper(name[:1]) + name[1:] + "\"" + m[4]
}

func convertDecided(d *memo.Decided) *gen.MemoDecided {
	if d == nil {
		return nil
	}
	return &gen.MemoDecided{Verb: d.Verb, Text: d.Text, At: d.At, Who: d.Who, Entry: d.Entry, Version: d.Version}
}
