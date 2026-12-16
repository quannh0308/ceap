package api

import (
	"context"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

func TestAuditEntriesReadInPlainWords(t *testing.T) {
	at := time.Date(2026, 12, 16, 6, 47, 0, 0, time.UTC)
	s := NewServer(config.Config{Stage: "dev"}, Deps{})
	for _, c := range []struct{ verb, text, want string }{
		{"need.request.open", "need.request.open olist_order_reviews/measured:review_comment_title", "Sent a data request on olist_order_reviews: review comment title"},
		{"unit.channel", "Set the data request channel of Retail to hand_off", "Set the data request channel of Retail to hand off"},
		{"need.answer.accepted", "Answered the data request measured:review_comment_title on olist_order_reviews: accepted", "Answered the data request review comment title on olist_order_reviews: accepted"},
		{"agent_off", "agent_off operations agent", "Turned off the operations agent"},
		{"propose", "propose proposal m41b1-guard-probe-2: unknown", "The operations agent proposed \"m41b1 guard probe 2\""},
		{"grant.expire", "The read grant of Retail on the dataset paysim expired after 90 days", "The read grant of Retail on the dataset paysim ended on 2026-12-16"},
		{"set", "set the remedy mode of x to auto", "Set the remedy mode of x to auto"},
		{"member.remove", "Removed the role of f4c8c468-20a1-709b-3874-96864855e2a6 on Customer care", "Removed the role of f4c8c468-20a1-709b-3874-96864855e2a6 on Customer care"},
	} {
		e := audit.Entry{Verb: c.verb, Text: c.text, At: at}
		if got := s.wordEntry(context.Background(), &e, c.text); got != c.want {
			t.Errorf("%s: got %q, want %q", c.verb, got, c.want)
		}
	}
}
