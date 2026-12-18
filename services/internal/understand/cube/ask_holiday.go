package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
)

// MinHolidays is the fewest weekday holidays the holiday question needs before it answers.
const MinHolidays = 5

func withoutHolidays(days []dayCell, h []Holiday) []dayCell {
	off := holidaySet(h)
	return slices.DeleteFunc(slices.Clone(days), func(d dayCell) bool {
		_, ok := off[d.day]
		return ok
	})
}

func holidaySet(h []Holiday) map[string]string {
	out := make(map[string]string, len(h))
	for _, d := range h {
		out[d.Day] = d.Name
	}
	return out
}

func daySQL(p Plan) string {
	return cubeCTE(p, "day", []string{"day", "day_type"}, []Value{col("rows"), col("clean_rows"), mapValue("sums", p.Distance, "s_d"), mapValue("sums", "_duration", "s_t")}) + " ORDER BY day"
}

// holidayEffect is one weekday holiday against the other weekdays of its month.
type holidayEffect struct {
	day, name    string
	rides, speed float64
}

// holidayEffects compares each weekday holiday with the weekdays of the same month that are no holiday.
func holidayEffects(days []dayCell, h []Holiday) []holidayEffect {
	off := holidaySet(h)
	base := map[string]*dryDays{}
	for _, d := range days {
		if _, hol := off[d.day]; hol || d.dayType != "weekday" || d.rides <= 0 {
			continue
		}
		b := base[d.month]
		if b == nil {
			b = &dryDays{}
			base[d.month] = b
		}
		b.rides += d.rides
		b.speed += d.speed
		b.n++
	}
	var out []holidayEffect
	for _, d := range days {
		name, hol := off[d.day]
		b := base[d.month]
		if !hol || d.dayType != "weekday" || b == nil || b.n < 2 {
			continue
		}
		out = append(out, holidayEffect{day: d.day, name: name, rides: d.rides/(b.rides/b.n) - 1, speed: d.speed/(b.speed/b.n) - 1})
	}
	return out
}

// tripHoliday asks how rides and trip speed move on public holidays, once the holiday table is loaded.
func (g grammar) tripHoliday(ctx context.Context, _ tripCubes) (found, bool, error) {
	q := Question{ID: "holiday_rides", Text: "How do rides and trip speed change on weekday public holidays?", Template: "trip.holiday.day",
		Slots: map[string]string{"dimension": "day, holiday", "metric": "rides, trip speed", "day_type": "weekday"}, Metric: "rides and trip speed",
		Formula: "rides and trip speed on each weekday holiday against the other weekdays of the same month", Columns: []string{g.p.Time, g.p.Distance},
		Enrichment: []string{SourceHolidays}, Method: MethodAggregate, Readiness: NeedsEnrichment}
	f := found{q: q, lever: ActMove, support: g.rows, share: 0.04, what: "the weekday rides on public holidays, about 10 days a year",
		needs: []need{{SourceHolidays, ReadyNow}}}
	f.a = Answer{Strength: StrengthObserved, Numbers: newNumbers(), Text: "The data holds no holiday calendar. The US federal holidays by date would answer this."}
	h, ok := g.ready(SourceHolidays)
	if !ok {
		return f, true, nil
	}
	sqlText := daySQL(g.p)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		err = joined(&f, err)
		return f, err == nil, err
	}
	days := readCubeDays(toStrings(rows))
	if len(days) == 0 {
		joinFailed(&f, errors.New("the cube has no day grain; a cube built before the day grain needs Build again"))
		return f, true, nil
	}
	f.a.SQL, f.q.Readiness = []string{sqlText}, ReadyNow
	holidayText(&f.a, holidayEffects(days, h.Holidays), len(h.Holidays))
	return f, true, nil
}

// readCubeDays reads day grain rows: day, day type, rows, clean rows, distance and duration sums.
func readCubeDays(rows [][]string) []dayCell {
	out := make([]dayCell, 0, len(rows))
	for _, r := range rows {
		if len(r) < 6 || len(r[0]) != 10 {
			continue
		}
		d := dayCell{day: r[0], dayType: r[1], month: r[0][:7], rides: mustFloat(r[2])}
		if t := mustFloat(r[5]); t > 0 {
			d.speed = mustFloat(r[4]) * secondsPerHour / t
		}
		out = append(out, d)
	}
	return out
}

func holidayText(a *Answer, effects []holidayEffect, kept int) {
	n := numbers(a.Numbers)
	n.put("holidays", float64(kept), 0)
	if len(effects) < MinHolidays {
		a.Text = fmt.Sprintf("Only %s weekday holidays join the data, fewer than the %s the engine needs.",
			fmtN(n.put("joined", float64(len(effects)), 0), 0), fmtN(n.put("min_holidays", MinHolidays, 0), 0))
		return
	}
	var rides, speed float64
	for _, e := range effects {
		rides += e.rides
		speed += e.speed
	}
	k := float64(len(effects))
	lo := slices.MinFunc(effects, func(a, b holidayEffect) int { return cmp.Compare(a.rides, b.rides) })
	hi := slices.MaxFunc(effects, func(a, b holidayEffect) int { return cmp.Compare(a.rides, b.rides) })
	putWords(n, lo.day+" "+hi.day)
	a.Text = fmt.Sprintf("The holiday table holds %s federal holidays in the range, and %s of them fall on a weekday of the data. "+
		"On those days rides were %s and trip speed %s against the other weekdays of the same month. "+
		"The largest drop in rides was %s on %s (%s); the smallest change was %s on %s (%s).%s",
		fmtN(float64(kept), 0), fmtN(n.put("joined", k, 0), 0), signed(n.put("rides", 100*rides/k, 1)), signed(n.put("speed", 100*speed/k, 1)),
		signed(n.put("lo_rides", 100*lo.rides, 1)), lo.name, lo.day, signed(n.put("hi_rides", 100*hi.rides, 1)), hi.name, hi.day, tripSpeedLabel)
	a.Limits = []string{
		"Federal holidays only: school breaks, parades and other city events are not in the table.",
		"These are matched rides, not demand.",
	}
}
