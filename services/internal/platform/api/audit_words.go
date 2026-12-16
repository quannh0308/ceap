package api

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

var (
	personSub     = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	needWord      = regexp.MustCompile(`\b[a-z]+:([a-z0-9_]+)\b`)
	proposalWords = regexp.MustCompile(`^propose proposal (\S+): (.*)$`)
)

// wordEntry words an entry in plain words when it is read: a person's id becomes their email, and the short code
// texts that older writers stored become a sentence. The stored entry does not change.
func (s *Server) wordEntry(ctx context.Context, e *audit.Entry, text string) string {
	text = plainAuditText(e, text)
	text = personSub.ReplaceAllStringFunc(text, func(sub string) string {
		if email := s.emailOf(ctx, sub); email != "" {
			return email
		}
		return sub
	})
	r, n := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(r)) + text[n:]
}

func plainAuditText(e *audit.Entry, text string) string {
	switch {
	case strings.HasPrefix(e.Verb, "need.request.") && strings.HasPrefix(text, e.Verb+" "):
		ds, need, _ := strings.Cut(strings.TrimPrefix(text, e.Verb+" "), "/")
		if status := strings.TrimPrefix(e.Verb, "need.request."); status != "open" {
			return "Data request on " + ds + ", " + status + ": " + needWords(need)
		}
		return "Sent a data request on " + ds + ": " + needWords(need)
	case strings.HasPrefix(e.Verb, "need."):
		return needWord.ReplaceAllStringFunc(text, needWords)
	case e.Verb == "unit.channel":
		return strings.ReplaceAll(text, "_", " ")
	case text == "agent_on operations agent":
		return "Turned on the operations agent"
	case text == "agent_off operations agent":
		return "Turned off the operations agent"
	case e.Verb == "grant.expire" && strings.HasSuffix(text, " expired after 90 days"):
		return strings.TrimSuffix(text, " expired after 90 days") + " ended on " + e.At.UTC().Format("2006-01-02")
	}
	if m := proposalWords.FindStringSubmatch(text); m != nil {
		name := strings.ReplaceAll(strings.TrimPrefix(m[1], "goal-"), "-", " ")
		if m[2] == "unknown" {
			return "The operations agent proposed \"" + name + "\""
		}
		return "The operations agent proposed \"" + name + "\": " + m[2]
	}
	return text
}

func needWords(need string) string {
	if _, rest, ok := strings.Cut(need, ":"); ok {
		need = rest
	}
	return strings.ReplaceAll(need, "_", " ")
}

func (s *Server) emailOf(ctx context.Context, sub string) string {
	if email := s.personName(ctx, &audit.Entry{ActorKind: audit.ActorPerson, Actor: sub}); email != "" {
		return email
	}
	return s.personEmail(ctx, sub)
}
