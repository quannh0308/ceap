package playbook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	envLive    = "CEAP_PLAYBOOK_LIVE"
	envRefresh = "CEAP_PLAYBOOK_REFRESH"
)

func TestEverySourceHasAStoredCopyThatHoldsItsQuote(t *testing.T) {
	now := time.Now().UTC()
	all := mustDomains(t)
	for i := range all {
		d := &all[i]
		for _, s := range d.AllSources() {
			if why := Stale(s.Read, now); why != "" {
				t.Errorf("%s %s: %s", d.ID, s.URL, why)
			}
			c, err := ReadCopy(CopyDir, s.URL)
			if err != nil {
				t.Errorf("%s %s: no stored copy: %v", d.ID, s.URL, err)
				continue
			}
			if c.URL != s.URL || !c.Holds(s.Quote) {
				t.Errorf("%s %s: the stored copy does not hold %q", d.ID, s.URL, s.Quote)
			}
		}
	}
}

func TestEverySourceAnswersLive(t *testing.T) {
	if os.Getenv(envLive) == "" && os.Getenv(envRefresh) == "" {
		t.Skip("set " + envLive + " to read the pages, or " + envRefresh + " to store new copies")
	}
	urls, quotes := QuotesByURL(mustDomains(t))
	now := time.Now().UTC()
	for _, u := range urls {
		text, err := Fetch(context.Background(), http.DefaultClient, u)
		if err != nil {
			t.Errorf("%s: %v", u, err)
			continue
		}
		c, err := NewCopy(u, text, quotes[u], now)
		if err != nil {
			t.Error(err)
			continue
		}
		if os.Getenv(envRefresh) != "" {
			refresh(t, c, now)
		}
	}
}

func refresh(t *testing.T, c Copy, now time.Time) {
	t.Helper()
	if err := WriteCopy(CopyDir, c); err != nil {
		t.Fatal(err)
	}
	all := mustDomains(t)
	for i := range all {
		name := all[i].ID + ".yaml"
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if next := SetReadDate(string(raw), c.URL, now.Format(ReadDate)); next != string(raw) {
			if err := os.WriteFile(name, []byte(next), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPageTextReadsWhatAPersonSees(t *testing.T) {
	page := `<html><head><style>p{}</style><script>var x="<p>no</p>";</script></head><body><p>Your goal is to be notified for a <span class="i">significant event</span>: an event &amp; more.</p><p>It&#8217;s &ldquo;done&rdquo;&nbsp;now</p></body></html>`
	got := PageText(page)
	want := `Your goal is to be notified for a significant event: an event & more. It's "done" now`
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestACopyKeepsTheTextAroundEachQuote(t *testing.T) {
	text := strings.Repeat("a ", 800) + "the quoted line é here " + strings.Repeat("b ", 800)
	c, err := NewCopy("https://x.test/p", text, []string{"the quoted line"}, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC))
	if err != nil || !c.Holds("the quoted line") || c.Holds("missing") || c.Fetched != "2026-12-19" || len(c.Excerpts[0]) >= len(text) {
		t.Fatalf("copy %+v %v", c, err)
	}
	if _, err := NewCopy("https://x.test/p", text, []string{"not there"}, time.Now()); err == nil {
		t.Fatal("a missing quote fails")
	}
	dir := t.TempDir()
	if err := WriteCopy(dir, c); err != nil {
		t.Fatal(err)
	}
	back, err := ReadCopy(dir, c.URL)
	if err != nil || back.SHA256 != c.SHA256 {
		t.Fatalf("read back %+v %v", back, err)
	}
	if _, err := ReadCopy(dir, "https://x.test/other"); err == nil {
		t.Fatal("no copy is an error")
	}
}

func TestFetchFailsOnAPageThatDoesNotAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("<p>hello <b>world</b></p>"))
	}))
	defer srv.Close()
	if got, err := Fetch(context.Background(), srv.Client(), srv.URL+"/ok"); err != nil || got != "hello world" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/gone"); err == nil {
		t.Fatal("a 404 fails")
	}
	if _, err := Fetch(context.Background(), srv.Client(), "http://127.0.0.1:1/none"); err == nil {
		t.Fatal("no answer fails")
	}
}

func TestStaleReadDates(t *testing.T) {
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	for read, stale := range map[string]bool{"2026-12-19": false, "2025-12-20": false, "2025-12-01": true, "2027-01-01": true, "soon": true} {
		if got := Stale(read, now) != ""; got != stale {
			t.Errorf("%s: stale %v", read, got)
		}
	}
}

func TestSetReadDateChangesOnlyThatSource(t *testing.T) {
	file := "    source:\n      url: https://a.test\n      read: \"2025-01-01\"\n      - url: https://b.test\n        read: \"2025-01-01\"\n"
	got := SetReadDate(file, "https://a.test", "2026-12-19")
	if !strings.Contains(got, "url: https://a.test\n      read: \"2026-12-19\"") || !strings.Contains(got, "b.test\n        read: \"2025-01-01\"") {
		t.Fatalf("got %s", got)
	}
}
