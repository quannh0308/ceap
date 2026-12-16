package business

import (
	"fmt"
	"strings"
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

func PlanNext(f *Fact) Next {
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
		if f.Action == "explain" {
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
