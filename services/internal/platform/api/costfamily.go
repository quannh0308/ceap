package api

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

// withCostFamily marks each request on a family or dataset route with that id, so a spend it makes names its family.
func withCostFamily(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := pathFamily(r.URL.Path); id != "" {
			r = r.WithContext(store.WithFamily(r.Context(), id))
		}
		next.ServeHTTP(w, r)
	})
}

func pathFamily(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "families" || parts[0] == "datasets") {
		return parts[1]
	}
	return ""
}

type familyNamed struct {
	Family  string `json:"family"`
	Dataset string `json:"dataset"`
}

// eventFamily is the family an event outside HTTP works for, read from the fields the events name it in.
func eventFamily(raw json.RawMessage) string {
	var e struct {
		familyNamed
		RefreshHome          string       `json:"refreshHome"`
		MineQuestions        string       `json:"mineQuestions"`
		ReadBrief            string       `json:"readBrief"`
		AskFamily            string       `json:"askFamily"`
		UnderstandingRefresh string       `json:"understandingRefresh"`
		Analyst              *familyNamed `json:"analyst"`
		CheckHypothesis      *familyNamed `json:"checkHypothesis"`
		ProposeActions       *familyNamed `json:"proposeActions"`
		Detail               *familyNamed `json:"detail"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return ""
	}
	nested := ""
	for _, n := range []*familyNamed{e.Analyst, e.CheckHypothesis, e.ProposeActions, e.Detail} {
		if n != nil {
			nested = cmp.Or(nested, n.Family, n.Dataset)
		}
	}
	return cmp.Or(e.Family, e.UnderstandingRefresh, e.AskFamily, e.ReadBrief, e.RefreshHome, e.MineQuestions, nested, e.Dataset)
}
