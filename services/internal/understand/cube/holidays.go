package cube

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Holiday is one public holiday by the date it is kept: a holiday on a Saturday is kept the Friday before, one on a
// Sunday the Monday after.
type Holiday struct {
	Day  string `json:"day"`
	Name string `json:"name"`
}

// holidayRule is one holiday of 5 U.S.C. 6103: a fixed date, or the nth weekday of a month (n = -1 is the last).
type holidayRule struct {
	name    string
	month   time.Month
	day     int
	weekday time.Weekday
	nth     int
	from    int
}

var federalRules = []holidayRule{
	{name: "New Year's Day", month: time.January, day: 1},
	{name: "Birthday of Martin Luther King, Jr.", month: time.January, weekday: time.Monday, nth: 3},
	{name: "Washington's Birthday", month: time.February, weekday: time.Monday, nth: 3},
	{name: "Memorial Day", month: time.May, weekday: time.Monday, nth: -1},
	{name: "Juneteenth National Independence Day", month: time.June, day: 19, from: 2021},
	{name: "Independence Day", month: time.July, day: 4},
	{name: "Labor Day", month: time.September, weekday: time.Monday, nth: 1},
	{name: "Columbus Day", month: time.October, weekday: time.Monday, nth: 2},
	{name: "Veterans Day", month: time.November, day: 11},
	{name: "Thanksgiving Day", month: time.November, weekday: time.Thursday, nth: 4},
	{name: "Christmas Day", month: time.December, day: 25},
}

func (r holidayRule) date(year int) time.Time {
	if r.day > 0 {
		d := time.Date(year, r.month, r.day, 0, 0, 0, 0, time.UTC)
		switch d.Weekday() {
		case time.Saturday:
			return d.AddDate(0, 0, -1)
		case time.Sunday:
			return d.AddDate(0, 0, 1)
		}
		return d
	}
	if r.nth < 0 {
		d := time.Date(year, r.month+1, 0, 0, 0, 0, 0, time.UTC)
		for d.Weekday() != r.weekday {
			d = d.AddDate(0, 0, -1)
		}
		return d
	}
	d := time.Date(year, r.month, 1, 0, 0, 0, 0, time.UTC)
	for d.Weekday() != r.weekday {
		d = d.AddDate(0, 0, 1)
	}
	return d.AddDate(0, 0, 7*(r.nth-1))
}

// FederalHolidays are the US federal holidays kept between two dates, YYYY-MM-DD, from the rules of the law.
func FederalHolidays(from, to string) ([]Holiday, error) {
	a, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, fmt.Errorf("holidays from %q: %w", from, err)
	}
	b, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return nil, fmt.Errorf("holidays to %q: %w", to, err)
	}
	var out []Holiday
	for y := a.Year() - 1; y <= b.Year()+1; y++ {
		for _, r := range federalRules {
			if y < r.from {
				continue
			}
			if d := r.date(y); !d.Before(a) && !d.After(b) {
				out = append(out, Holiday{Day: d.Format(time.DateOnly), Name: r.name})
			}
		}
	}
	slices.SortFunc(out, func(x, y Holiday) int { return strings.Compare(x.Day, y.Day) })
	return out, nil
}
