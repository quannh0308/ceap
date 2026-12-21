package askceap

import (
	"regexp"
	"slices"
	"strings"
)

var deliveredWords = regexp.MustCompile(`(?i)\b(deliver\w*|reach\w*|arriv\w*|receiv\w*|late|on time|early)\b`)

var carrierWords = regexp.MustCompile(`(?i)\b(carriers?|courier\w*|ship\w*|dispatch\w*|hand\w*|logistics|post office)\b`)

// foldDeliveryDate reads a question about when orders were delivered, reached the customer or came late on the
// customer's delivery date, not the date the seller handed the order to the carrier: in Olist an order is late when
// order_delivered_customer_date is after order_estimated_delivery_date. When CEAP may not read the customer's date,
// such as one tagged personal, the plan is refused: the carrier date would answer another question.
func (c *Checked) foldDeliveryDate(text string) error {
	if c.Table.Cube || !deliveredWords.MatchString(text) || carrierWords.MatchString(text) {
		return nil
	}
	if err := c.refuseHiddenCustomerDate(); err != nil {
		return err
	}
	swapped := false
	c.Plan.Filters = slices.Clone(c.Plan.Filters)
	c.Plan.Groups = slices.Clone(c.Plan.Groups)
	for i := range c.Plan.Filters {
		swapped = c.swapFilter(&c.Plan.Filters[i]) || swapped
	}
	for i, g := range c.Plan.Groups {
		if to, ok := c.customerDate(g); ok {
			c.Plan.Groups[i], swapped = to, true
		}
	}
	if swapped {
		c.Notes = append(c.Notes, "CEAP read delivered as the date the order reached the customer, not the date it was handed to the carrier.")
	}
	return nil
}

func (c *Checked) refuseHiddenCustomerDate() error {
	for _, name := range c.carrierColumns() {
		to, ok := c.customerDate(name)
		if !ok {
			continue
		}
		if col, _ := c.Table.Column(strings.TrimPrefix(to, cutPrefix(to))); col.Hidden {
			return refuse("the question asks when orders reached the customer, and CEAP may not read %s; the carrier date answers another question", col.Name)
		}
	}
	return nil
}

func (c *Checked) swapFilter(f *Filter) bool {
	swapped := false
	if to, ok := c.customerDate(f.Column); ok {
		f.Column, swapped = to, true
	}
	if other, ok := otherColumnOf(*f); ok {
		if to, ok := c.customerDate(other); ok {
			f.Value, swapped = map[string]any{"column": to}, true
		}
	}
	return swapped
}

// carrierColumns are the plan's filter, comparison and group columns.
func (c *Checked) carrierColumns() []string {
	names := slices.Clone(c.Plan.Groups)
	for _, f := range c.Plan.Filters {
		names = append(names, f.Column)
		if other, ok := otherColumnOf(f); ok {
			names = append(names, other)
		}
	}
	return names
}

func cutPrefix(name string) string {
	if cut, _, ok := timeCut(name); ok {
		return cut + ":"
	}
	return ""
}

// customerDate is the customer's time column that a carrier time column stands beside, keeping a time cut such as
// year:, when the table holds one.
func (c *Checked) customerDate(name string) (string, bool) {
	cut, column, timed := timeCut(name)
	if !timed {
		column = name
	}
	if !strings.Contains(column, "carrier") {
		return name, false
	}
	to := strings.Replace(column, "carrier", "customer", 1)
	if col, ok := c.Table.Column(to); !ok || !col.Time {
		return name, false
	}
	if timed {
		return cut + ":" + to, true
	}
	return to, true
}
