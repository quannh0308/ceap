package business

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	NextProgram = "program"
	NextCheck   = "check"
	NextRequest = "request"
)

type Next struct {
	Kind     string
	Label    string
	Template string
	Goal     string
	Rule     string
	Spec     string
	Gaps     string
}

// AsksForReviews says whether the family can ask for reviews after delivery: the shop pack is active and it has a review table and a delivery time.
func AsksForReviews(g Group) bool {
	if !shopActive(g.Packs) {
		return false
	}
	reviews, delivered := false, false
	for _, t := range g.Tables {
		for i := range t.Columns {
			c := &t.Columns[i]
			reviews = reviews || IsScore(*c) && reviewName.MatchString(plain(t.Dataset+c.Name))
			delivered = delivered || IsTime(*c) && deliverAt.MatchString(plain(c.Name))
		}
	}
	return reviews && delivered
}

var reviewName = regexp.MustCompile(`review|score|rating|star`)

func shopActive(active []packs.Pack) bool {
	return len(active) == 0 || slices.ContainsFunc(active, func(p packs.Pack) bool { return p.Name == "shop" })
}

func PlanNext(f *Fact, reviews bool) Next {
	cols := strings.Join(f.Columns, ", ")
	switch f.Kind {
	case "contradiction":
		if len(f.Columns) < 2 {
			return Next{Kind: NextCheck, Label: fmt.Sprintf("Review the checks of %s", f.Dataset)}
		}
		return Next{Kind: NextCheck, Label: fmt.Sprintf("Propose a check on %s", f.Dataset),
			Rule: fmt.Sprintf("%s >= %s - INTERVAL '1' DAY", f.Columns[0], f.Columns[1])}
	case "target":
		return f.Next
	case "segment":
		return Next{Kind: NextProgram, Label: "Start a program for these segments", Template: "customer-value"}
	case "repeat":
		return Next{Kind: NextProgram, Label: "Start a program for the repeat " + words(cols), Template: "customer-value"}
	case "relation":
		if f.Action == "explain" && reviews {
			return Next{Kind: NextProgram, Label: "Ask for reviews after delivery", Template: "review-request"}
		}
		return Next{Kind: NextProgram, Label: "Start a program from this", Goal: "Act on the rows where " + f.Question}
	case "repeated_text":
		return Next{Kind: NextRequest, Label: "Ask the owner for the real " + words(cols)}
	case "outlier", "spike":
		return Next{Kind: NextCheck, Label: fmt.Sprintf("Review the checks of %s", f.Dataset)}
	}
	return Next{Kind: NextProgram, Label: "Start a program from this", Goal: fmt.Sprintf("Look after the %s values in %s: %s", words(cols), f.Dataset, f.Finding)}
}
