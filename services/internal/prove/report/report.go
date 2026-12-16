// Package report keeps reports: ordered blocks of pinned numbers, charts, text and memos, one block per slide.
package report

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

const (
	KindHeading = "heading"
	KindText    = "text"
	KindNumber  = "number"
	KindChart   = "chart"
	KindMemo    = "memo"
	LayoutFull  = "full"
	LayoutHalf  = "half"
	LayoutTitle = "title"
	MaxBlocks   = 40
)

var (
	ErrBadBlock = errors.New("bad report block")
	anyDigit    = regexp.MustCompile(`\d`)
	tags        = regexp.MustCompile(`\{pin:([0-9a-f]{64})\}`)
)

// Block is one block of a report; a later slide export makes one 16:9 slide of it.
type Block struct {
	ID     string      `json:"id"`
	Kind   string      `json:"kind"`
	Text   string      `json:"text,omitempty"`
	Pin    string      `json:"pin,omitempty"`
	Value  *float64    `json:"value,omitempty"`
	Unit   string      `json:"unit,omitempty"`
	Label  string      `json:"label,omitempty"`
	Typed  bool        `json:"typed,omitempty"`
	Memo   string      `json:"memo,omitempty"`
	Chart  *memo.Chart `json:"chart,omitempty"`
	Layout string      `json:"layout"`
	Footer string      `json:"footer,omitempty"`
	Note   string      `json:"note,omitempty"`
}

// Report is one stored version of a report.
type Report struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Version int       `json:"version"`
	SavedAt time.Time `json:"savedAt"`
	Blocks  []Block   `json:"blocks"`
}

var defaultLayout = map[string]string{KindHeading: LayoutTitle, KindNumber: LayoutHalf, KindText: LayoutFull, KindChart: LayoutFull, KindMemo: LayoutFull}

// Normalize checks each block against its pins, marks typed numbers and text, and sets the layout and the footer.
func Normalize(blocks []Block, pins map[string]pin.Pin) ([]Block, error) {
	if len(blocks) > MaxBlocks {
		return nil, fmt.Errorf("%d blocks, at most %d: %w", len(blocks), MaxBlocks, ErrBadBlock)
	}
	out := make([]Block, 0, len(blocks))
	for i := range blocks {
		b := blocks[i]
		if _, ok := defaultLayout[b.Kind]; !ok {
			return nil, fmt.Errorf("block %d kind %q: %w", i+1, b.Kind, ErrBadBlock)
		}
		b.ID = cmpOr(b.ID, fmt.Sprintf("b%d", i+1))
		b.Layout = cmpOr(b.Layout, defaultLayout[b.Kind])
		if err := checkBlock(&b, pins); err != nil {
			return nil, fmt.Errorf("block %d: %w", i+1, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func checkBlock(b *Block, pins map[string]pin.Pin) error {
	switch b.Kind {
	case KindNumber:
		return checkNumber(b, pins)
	case KindChart:
		if b.Chart == nil || b.Pin == "" {
			return fmt.Errorf("a chart needs its chart and pin: %w", ErrBadBlock)
		}
		return footBlock(b, pins)
	case KindMemo:
		if b.Memo == "" {
			return fmt.Errorf("a memo block needs the memo id: %w", ErrBadBlock)
		}
	case KindText, KindHeading:
		return checkText(b, pins)
	}
	return nil
}

func checkNumber(b *Block, pins map[string]pin.Pin) error {
	if b.Pin == "" {
		if b.Value == nil {
			return fmt.Errorf("a number needs a pin or a typed value: %w", ErrBadBlock)
		}
		b.Typed = true
		return nil
	}
	if err := footBlock(b, pins); err != nil {
		return err
	}
	v, p := pin.Number(ptr(pins[b.Pin])), pins[b.Pin]
	b.Value, b.Typed, b.Label = &v, false, cmpOr(b.Label, p.Label)
	b.Unit = cmpOr(b.Unit, cmpOr(p.Params["unit"], "count"))
	b.Note = p.Params["note"]
	return nil
}

func checkText(b *Block, pins map[string]pin.Pin) error {
	for _, m := range tags.FindAllStringSubmatch(b.Text, -1) {
		if _, ok := pins[m[1]]; !ok {
			return fmt.Errorf("text names pin %s that is not stored: %w", m[1], ErrBadBlock)
		}
	}
	b.Typed = anyDigit.MatchString(tags.ReplaceAllString(b.Text, ""))
	return nil
}

func footBlock(b *Block, pins map[string]pin.Pin) error {
	p, ok := pins[b.Pin]
	if !ok {
		return fmt.Errorf("pin %s is not stored: %w", b.Pin, ErrBadBlock)
	}
	b.Footer = Footer(p)
	return nil
}

// Footer is the line printed under a pinned block: the pin id, the data versions it read and its run time.
func Footer(p pin.Pin) string {
	reads := make([]string, 0, len(p.Reads))
	for _, r := range p.Reads {
		reads = append(reads, fmt.Sprintf("%s v%d", r.Dataset, r.Version))
	}
	data := "data versions in its inputs"
	if len(reads) > 0 {
		data = strings.Join(reads, ", ")
	}
	return fmt.Sprintf("pin %s · %s · ran %s", p.ID[:12], data, p.RanAt.UTC().Format("2006-01-02 15:04Z"))
}

// PinsOf lists the pin ids a set of blocks names, for loading them.
func PinsOf(blocks []Block) []string {
	out := []string{}
	for i := range blocks {
		b := &blocks[i]
		if b.Pin != "" {
			out = append(out, b.Pin)
		}
		for _, m := range tags.FindAllStringSubmatch(b.Text, -1) {
			out = append(out, m[1])
		}
	}
	return out
}

func ptr(p pin.Pin) *pin.Pin { return &p }

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}
