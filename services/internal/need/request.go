package need

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var ownerStatuses = []string{RequestOpen, RequestAccepted, RequestDeclined}

func BuildRequestText(n Need, datasetID, link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Data request for %s: %s.\n", datasetID, strings.TrimSuffix(n.What, "."))
	fmt.Fprintf(&b, "Why it matters: %s\n", ensurePeriod(n.Why))
	fmt.Fprintf(&b, "Reach: %s rows.\n", FormatCount(n.Rows))
	if len(n.Unlocks) > 0 {
		fmt.Fprintf(&b, "It unlocks: %s.\n", strings.Join(n.Unlocks, ", "))
	}
	if s := n.Suggested; s != nil {
		fmt.Fprintf(&b, "Suggested column: %s (%s)", s.Column, s.Type)
		if s.Personal {
			b.WriteString(", personal data: CEAP masks it and never shows its values")
		}
		b.WriteString(".\n")
	}
	if link != "" {
		fmt.Fprintf(&b, "Dataset page: %s\n", link)
	}
	return b.String()
}

func ensurePeriod(text string) string {
	if strings.HasSuffix(text, ".") {
		return text
	}
	return text + "."
}

func SetRequest(n Need, status, channel, person string, now time.Time) (Request, error) {
	if n.Status == StatusDelivered || n.Status == StatusRejected || n.Status == StatusProposed {
		return Request{}, fmt.Errorf("request need %s in status %s: %w", n.ID, n.Status, ErrBadRequest)
	}
	if status == "" {
		status = RequestOpen
	}
	if !slices.Contains(ownerStatuses, status) {
		return Request{}, fmt.Errorf("request need %s with status %q: %w", n.ID, status, ErrBadRequest)
	}
	if channel == "" {
		channel = ChannelCopy
	}
	r := Request{NeedID: n.ID, Channel: channel, Status: status, SentAt: now, UpdatedBy: person,
		What: strings.TrimPrefix(n.What, "No "), Rows: n.Rows, Unlocks: n.Unlocks}
	if n.Request != nil {
		r.SentAt = n.Request.SentAt
	}
	return r, nil
}

func FindStale(needs []Need, now time.Time, age time.Duration) []Need {
	var out []Need
	for i := range needs {
		if r := needs[i].Request; r != nil && r.Status == RequestOpen && now.Sub(r.SentAt) > age {
			out = append(out, needs[i])
		}
	}
	return out
}

func DescribeTop(n Need) string {
	return "Data to ask for first: " + strings.TrimSuffix(n.What, ".") + ". " + ensurePeriod(n.Why)
}
