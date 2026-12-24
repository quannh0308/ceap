package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	slowPagesPrefix = "SLOWPAGES#"
	slowPagesSK     = "LATEST"
	// slowPageMs is the time to idle over which a page is slow.
	slowPageMs = 5000
	// slowPageDays is how long a slow page stays a quality issue after its last slow load.
	slowPageDays = 7
	// slowPageRepeats is how many slow loads of one page in the window make it an issue: one slow load is noise.
	slowPageRepeats = 3
)

var pageRoute = regexp.MustCompile(`^[a-z][a-z/-]{0,63}$`)

// slowPage is the slowest recent load of one page of a family: its route name, how long it took and when.
type slowPage struct {
	Page string    `json:"page"`
	Ms   int       `json:"ms"`
	At   time.Time `json:"at"`
	// Loads counts the page's slow loads in the window; a record written before it was kept counts one.
	Loads int `json:"loads,omitempty"`
}

// PostPageTiming records that a page of the family took longer than the bar to load. Only the route name and the time
// are kept, so no id, query or person's data is stored.
func (s *Server) PostPageTiming(ctx context.Context, req gen.PostPageTimingRequestObject) (gen.PostPageTimingResponseObject, error) {
	if req.Body == nil || !pageRoute.MatchString(req.Body.Page) || strings.Contains(req.Body.Page, "//") {
		return nil, &dataset.FieldError{Field: "page", Reason: "name the page by its route, such as products"}
	}
	if req.Body.Ms < slowPageMs || req.Body.Ms > 600000 {
		return nil, &dataset.FieldError{Field: "ms", Reason: fmt.Sprintf("report only a page over %d ms", slowPageMs)}
	}
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if s.deps.Home.Blobs == nil {
		return gen.PostPageTiming204Response{}, nil
	}
	pages, err := s.readSlowPages(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	now := s.deps.Now().UTC()
	pages = keepSlowPage(pages, slowPage{Page: req.Body.Page, Ms: req.Body.Ms, At: now}, now)
	body, err := json.Marshal(pages)
	if err != nil {
		return nil, err
	}
	if err := s.deps.Home.Blobs.PutBlob(ctx, slowPagesPrefix+f.ID, slowPagesSK, body, now); err != nil {
		return nil, err
	}
	return gen.PostPageTiming204Response{}, nil
}

// keepSlowPage puts one slow load in the list, one entry per page holding its newest load, and drops pages whose last
// slow load is older than the window.
func keepSlowPage(pages []slowPage, p slowPage, now time.Time) []slowPage {
	p.Loads = 1
	for _, o := range pages {
		if o.Page == p.Page && now.Sub(o.At) <= slowPageDays*24*time.Hour {
			p.Loads += max(o.Loads, 1)
		}
	}
	pages = slices.DeleteFunc(pages, func(o slowPage) bool { return o.Page == p.Page || now.Sub(o.At) > slowPageDays*24*time.Hour })
	return append(pages, p)
}

func (s *Server) readSlowPages(ctx context.Context, family string) ([]slowPage, error) {
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, slowPagesPrefix+family, slowPagesSK)
	if err != nil || !ok {
		return nil, err
	}
	var out []slowPage
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, nil
	}
	return out, nil
}

// slowPageIssues are the family's pages that took over the bar to load in the last week, one quality issue each: a
// page must read precomputed summaries, so a slow one is CEAP's to fix.
func (s *Server) slowPageIssues(ctx context.Context, f home.Family) []gen.QualityIssue {
	if s.deps.Home.Blobs == nil {
		return nil
	}
	pages, err := s.readSlowPages(ctx, f.ID)
	if err != nil {
		return nil
	}
	now := s.deps.Now().UTC()
	var out []gen.QualityIssue
	for _, p := range pages {
		if now.Sub(p.At) > slowPageDays*24*time.Hour || p.Loads < slowPageRepeats {
			continue
		}
		sev := "low"
		label := fmt.Sprintf("The %s page was slow %d times in %d days, the last taking %.1f s on %s, over the %d s a page may take.", pageWords(p.Page), p.Loads,
			slowPageDays, float64(p.Ms)/1000, p.At.Format("2 Jan 15:04")+" UTC", slowPageMs/1000)
		out = append(out, gen.QualityIssue{Id: "slow-page-" + strings.ReplaceAll(p.Page, "/", "-"), Label: label, Dataset: f.ID, Count: 1, Unit: "pages",
			FixBy: "ceap", Severity: &sev})
	}
	return out
}

// pageWords reads a route name in words: "models/ideas" reads "models, ideas"; the family's own Summary is "".
func pageWords(route string) string {
	if route == "summary" {
		return "Summary"
	}
	return strings.ReplaceAll(strings.ReplaceAll(route, "/", ", "), "-", " ")
}
