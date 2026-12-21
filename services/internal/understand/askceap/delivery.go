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
// order_delivered_customer_date is after order_estimated_delivery_date.
func (c *Checked) foldDeliveryDate(text string) {
	if c.Table.Cube || !deliveredWords.MatchString(text) || carrierWords.MatchString(text) {
		return
	}
	swapped := false
	c.Plan.Filters = slices.Clone(c.Plan.Filters)
	c.Plan.Groups = slices.Clone(c.Plan.Groups)
	for i := range c.Plan.Filters {
		f := &c.Plan.Filters[i]
		if to, ok := c.customerDate(f.Column); ok {
			f.Column, swapped = to, true
		}
		if other, ok := otherColumnOf(*f); ok {
			if to, ok := c.customerDate(other); ok {
				f.Value, swapped = map[string]any{"column": to}, true
			}
		}
	}
	for i, g := range c.Plan.Groups {
		if to, ok := c.customerDate(g); ok {
			c.Plan.Groups[i], swapped = to, true
		}
	}
	if swapped {
		c.Notes = append(c.Notes, "CEAP read delivered as the date the order reached the customer, not the date it was handed to the carrier.")
	}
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
