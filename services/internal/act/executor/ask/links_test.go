package ask

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestLinkBuilderSignsATokenForTheAction(t *testing.T) {
	key := []byte("k")
	build := NewLinkBuilder("https://api.example/", key, func() time.Time { return fixedNow })
	links, err := build(store.Action{RunID: "r1", ActionID: "a1"})
	if err != nil || !strings.HasPrefix(links.AnswerURL, "https://api.example/answer?token=") || links.OptOutURL != links.AnswerURL+"&stop=1" {
		t.Fatalf("links %+v, err %v", links, err)
	}
	u, _ := url.Parse(links.AnswerURL)
	c, err := result.VerifyToken(key, u.Query().Get("token"), fixedNow)
	if err != nil || c.ActionID != "a1" || !c.Expires.Equal(fixedNow.Add(result.TokenTTL)) {
		t.Fatalf("claims %+v, err %v", c, err)
	}
	if _, err := NewLinkBuilder("http://api.example", key, time.Now)(store.Action{}); err == nil {
		t.Fatal("a plain http URL must fail")
	}
}

func TestLinkBuilderPointsAHoldAskAtItsHold(t *testing.T) {
	key := []byte("k")
	links, err := NewLinkBuilder("https://api.example", key, func() time.Time { return fixedNow })(store.Action{RunID: "r1", ActionID: "h1" + HoldAskSuffix})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(links.AnswerURL)
	c, err := result.VerifyToken(key, u.Query().Get("token"), fixedNow)
	if err != nil || c.ActionID != "h1" {
		t.Fatalf("claims %+v, err %v", c, err)
	}
}
