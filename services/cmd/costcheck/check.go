package main

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	TagKey        = "ceap:stage"
	monthLayout   = "2006-01"
	StateChecked  = "checked"
	StateLinked   = "off_linked_account"
	StateTagOff   = "off_tag_not_on"
	StateNoBill   = "no_bill"
	percent       = 100
	turnOnInWords = "In the payer account's Billing and Cost Management console, open Cost allocation tags, select ceap:stage and choose Activate; Cost Explorer then splits the bill by stage from the next day."
)

// Explorer is the two Cost Explorer reads.
type Explorer interface {
	TagState(ctx context.Context, key string) (string, error)
	StageCost(ctx context.Context, key, value string, start, end time.Time) (float64, error)
}

// Book is the ledger's stage total by day and the month record.
type Book interface {
	ReadDays(ctx context.Context, family string, first, last time.Time) ([]store.CostDay, error)
	PutMonth(ctx context.Context, c store.MonthCheck) error
}

// Deps are what the monthly check reads and writes.
type Deps struct {
	Explorer Explorer
	Book     Book
	Stage    string
	Now      func() time.Time
}

// Check compares last month's ledger total for the stage with Cost Explorer's bill for the stage tag and stores the
// ratio at COST#_stage / MONTH#<yyyy-mm>. When the tag is not on, it stores that state in plain words instead.
func Check(ctx context.Context, d Deps) (store.MonthCheck, error) {
	now := d.Now().UTC()
	end := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	start := end.AddDate(0, -1, 0)
	c := store.MonthCheck{Month: start.Format(monthLayout), TagKey: TagKey, TagValue: d.Stage, CheckedAt: now.Format(time.RFC3339)}
	days, err := d.Book.ReadDays(ctx, store.CostAll, start, end.AddDate(0, 0, -1))
	if err != nil {
		return c, err
	}
	for _, day := range days {
		c.LedgerUSD += day.Total()
	}
	c.DaysInBook = len(days)
	if err := compare(ctx, d, &c, start, end); err != nil {
		return c, err
	}
	return c, d.Book.PutMonth(ctx, c)
}

// compare reads the tag's state and the stage's bill, and says the result. A linked account cannot read the tag's
// state, so its bill decides: a tagged cost means the payer turned the tag on.
func compare(ctx context.Context, d Deps, c *store.MonthCheck, start, end time.Time) error {
	state, err := d.Explorer.TagState(ctx, TagKey)
	linked := Linked(err)
	if err != nil && !linked {
		return fmt.Errorf("read the %s tag: %w", TagKey, err)
	}
	if !linked && state != TagActive {
		c.State, c.Words = StateTagOff, "The monthly cost check is off: the ceap:stage cost allocation tag is not turned on. "+turnOnInWords
		return nil
	}
	if c.BillUSD, err = d.Explorer.StageCost(ctx, TagKey, d.Stage, start, end); err != nil {
		return fmt.Errorf("read the bill of %s=%s: %w", TagKey, d.Stage, err)
	}
	switch {
	case c.BillUSD == 0 && linked:
		c.State, c.Words = StateLinked, "The monthly cost check is off: this is a linked account, so only the payer account can turn on the ceap:stage cost allocation tag, and Cost Explorer shows no cost for it yet. "+turnOnInWords
	case c.BillUSD == 0:
		c.State, c.Words = StateNoBill, fmt.Sprintf("Cost Explorer shows no cost for ceap:stage %s in %s, so there is nothing to compare yet.", d.Stage, c.Month)
	default:
		c.State, c.Ratio = StateChecked, c.LedgerUSD/c.BillUSD
		c.Words = fmt.Sprintf("CEAP's own records cover %d%% of this stage's AWS bill last month.", int(math.Round(c.Ratio*percent)))
	}
	return nil
}
