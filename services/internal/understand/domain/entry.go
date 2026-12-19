package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

// KindPractice is the knowledge entry kind of a practice and its state; platform/kb adds it to the entry kinds.
const KindPractice = "practice"

var dataWords = map[string]string{
	DataInForce:    "Already in force",
	DataAgainst:    "Your data speaks against it",
	DataAgrees:     "Your data agrees",
	DataNotChecked: "Industry practice, not checked on your data",
}

var resultWords = map[string]string{
	ResultInForce:     "in force",
	ResultAgrees:      "agrees",
	ResultAgainst:     "speaks against it",
	ResultSaysNothing: "says nothing",
	ResultFailed:      "did not run",
}

// Chip is the two-part state chip of a practice, such as "Already in force · Not yours to set".
func Chip(s PracticeState) string {
	setter := "Yours to set"
	if s.Setter == SetterNotYou {
		setter = "Not yours to set"
	}
	return dataWords[s.Data] + " · " + setter
}

// PracticeEntries are the knowledge entries of the practices of one family state, one per practice.
func PracticeEntries(meta askceap.Meta, states []PracticeState) []askceap.Entry {
	out := make([]askceap.Entry, 0, len(states))
	for _, s := range states {
		d, ok := playbook.Find(s.Domain)
		if !ok {
			continue
		}
		for i := range d.Practices {
			if d.Practices[i].ID == s.Practice {
				out = append(out, practiceEntry(meta, &d, &d.Practices[i], s))
			}
		}
	}
	return out
}

func practiceEntry(meta askceap.Meta, d *playbook.Domain, p *playbook.Practice, s PracticeState) askceap.Entry {
	var b strings.Builder
	fmt.Fprintf(&b, "Industry practice for %s: %s. %s State on this data: %s.", d.Title, p.Title, p.Says, Chip(s))
	if s.SetterName != "" {
		fmt.Fprintf(&b, " %s sets it.", s.SetterName)
	}
	for _, c := range s.Checks {
		fmt.Fprintf(&b, " Check %s: %s.", strings.ReplaceAll(c.ID, "_", " "), resultWords[c.Result])
	}
	for _, src := range p.Sources {
		fmt.Fprintf(&b, " Source: %s (read %s): %q", src.URL, src.Read, src.Quote)
	}
	text := b.String()
	if len(text) > askceap.MaxEntryText {
		text = text[:askceap.MaxEntryText]
	}
	meta.Kind = KindPractice
	sum := sha256.Sum256([]byte(text))
	id := fmt.Sprintf("%s#v%d#%s#%s#%s", meta.Family, meta.Version, KindPractice, p.ID, hex.EncodeToString(sum[:4]))
	return askceap.Entry{ID: id, Text: text, Meta: meta}
}
