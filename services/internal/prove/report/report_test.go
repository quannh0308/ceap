package report

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

var ran = time.Date(2026, 12, 15, 14, 9, 0, 0, time.UTC)

func stored() map[string]pin.Pin {
	v := 99441.0
	p := pin.Pin{ID: strings.Repeat("a", 64), Kind: pin.KindSQL, Label: "orders", Value: &v, RanAt: ran, Reads: []pin.Read{{Dataset: "olist_orders_full", Version: 1}}}
	c := pin.Pin{ID: strings.Repeat("b", 64), Kind: pin.KindJob, Label: "bands", RanAt: ran}
	return map[string]pin.Pin{p.ID: p, c.ID: c}
}

func TestNormalizeKeepsOrderAndMarksTyped(t *testing.T) {
	typed := 2.0
	in := []Block{
		{Kind: KindHeading, Text: "Olist, December"},
		{Kind: KindNumber, Pin: strings.Repeat("a", 64)},
		{Kind: KindChart, Pin: strings.Repeat("b", 64), Chart: &memo.Chart{Title: "Bands"}},
		{Kind: KindText, Text: "We plan 2 more campaigns in Q1."},
		{Kind: KindText, Text: "Orders: {pin:" + strings.Repeat("a", 64) + "}."},
		{Kind: KindNumber, Value: &typed, Label: "campaigns"},
		{Kind: KindMemo, Memo: "cut-bad-reviews-1"},
	}
	got, err := Normalize(in, stored())
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Layout != LayoutTitle || got[1].Layout != LayoutHalf || got[2].Layout != LayoutFull || got[0].ID != "b1" {
		t.Fatalf("layouts %+v", got)
	}
	if *got[1].Value != 99441 || got[1].Typed || got[1].Label != "orders" || got[1].Footer != "pin aaaaaaaaaaaa · olist_orders_full v1 · ran 2026-12-15 14:09Z" {
		t.Fatalf("number %+v", got[1])
	}
	if !got[3].Typed || got[4].Typed || !got[5].Typed || !strings.Contains(got[2].Footer, "data versions in its inputs") {
		t.Fatalf("typed marks %+v", got)
	}
	if ids := PinsOf(got); len(ids) != 3 {
		t.Fatalf("pins %v", ids)
	}
}

func TestNormalizeRefusesBadBlocks(t *testing.T) {
	cases := [][]Block{
		{{Kind: "slide"}},
		{{Kind: KindNumber}},
		{{Kind: KindNumber, Pin: strings.Repeat("c", 64)}},
		{{Kind: KindChart, Pin: strings.Repeat("b", 64)}},
		{{Kind: KindMemo}},
		{{Kind: KindText, Text: "{pin:" + strings.Repeat("c", 64) + "}"}},
		make([]Block, MaxBlocks+1),
	}
	for i, c := range cases {
		if _, err := Normalize(c, stored()); !errors.Is(err, ErrBadBlock) {
			t.Errorf("case %d: %v", i, err)
		}
	}
}
