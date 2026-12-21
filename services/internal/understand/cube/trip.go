package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

const (
	TopPlaces      = 15
	MinPlaceRides  = 100_000
	MinYearMonths  = 12
	secondsPerHour = 3600.0
)

// year sums a month grain by its year, keeping only years with all 12 months.
func years(cells Cells) (labels []string, sums []map[string]float64) {
	by := map[string]map[string]float64{}
	months := map[string]int{}
	for _, c := range cells.Rows {
		if len(c.Key[0]) < 4 {
			continue
		}
		y := c.Key[0][:4]
		if by[y] == nil {
			by[y] = map[string]float64{}
		}
		for k, v := range c.N {
			by[y][k] += v
		}
		months[y]++
	}
	for y := range by {
		if months[y] >= MinYearMonths {
			labels = append(labels, y)
		}
	}
	slices.Sort(labels)
	for _, y := range labels {
		sums = append(sums, by[y])
	}
	return labels, sums
}

func tripValues(p Plan) []Value {
	out := []Value{col("rows"), col("clean_rows"), col("card"), col("cash"), col("impossible")}
	for _, m := range []string{p.Distance, p.Amount, clean.Duration} {
		if m != "" {
			out = append(out, mapValue("sums", m, "s_"+m))
		}
	}
	return out
}

func tellTrip(ctx context.Context, q readout.QueryRunner, p Plan, s *Story, names PlaceNames) ([]Statement, error) {
	var month, hours, places Cells
	var digests map[string]Centroids
	var dsql string
	errs := make([]error, 4)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		month, errs[0] = readGrain(ctx, q, p, "month", []string{"month"}, tripValues(p))
	}()
	go func() {
		defer wg.Done()
		hours, errs[1] = readGrain(ctx, q, p, "hour_day", []string{"hour", "day_type"}, tripValues(p))
	}()
	go func() {
		defer wg.Done()
		places, errs[2] = readGrain(ctx, q, p, "place_band", []string{"place", "day_type", "extra"}, tripValues(p))
	}()
	go func() { defer wg.Done(); digests, dsql, errs[3] = readDigests(ctx, q, p, "month") }()
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	labels, sums := years(month)
	s.CleanDrop, s.CleanByYear = cleanDrop(labels, sums)
	out := []Statement{tripVolume(month, labels, sums), tripPayment(p, month, labels, sums), tripFare(p, month, labels, sums, digests, dsql)}
	out = append(out, tripHours(p, hours)...)
	out = append(out, tripPlaces(p, places, names)...)
	return slices.DeleteFunc(out, func(st Statement) bool { return st.Text == "" }), nil
}

func cleanDrop(labels []string, sums []map[string]float64) (string, []Point) {
	if len(labels) == 0 {
		return "", nil
	}
	var rows, dropped, impossible float64
	var points []Point
	parts := make([]string, 0, len(labels))
	for i, y := range labels {
		d := sums[i]["rows"] - sums[i]["clean_rows"]
		rows, dropped, impossible = rows+sums[i]["rows"], dropped+d, impossible+sums[i]["impossible"]
		points = append(points, Point{y, d})
		parts = append(parts, fmt.Sprintf("%s in %s", count(d), y))
	}
	text := fmt.Sprintf("The clean rules leave out %s of %s rows (%s): %s.", count(dropped), count(rows), pct(dropped/rows), strings.Join(parts, ", "))
	if impossible > 0 {
		text += fmt.Sprintf(" Of them, %s hold an impossible value or a reversal; the rest are very short, very slow or very cheap rides.", count(impossible))
	}
	return text, points
}

func linePoints(cells Cells, value func(Cell) float64) []Point {
	out := make([]Point, 0, len(cells.Rows))
	for _, c := range cells.Rows {
		out = append(out, Point{strings.Join(c.Key, " "), round(value(c), 4)})
	}
	return out
}

func tripVolume(month Cells, labels []string, sums []map[string]float64) Statement {
	if len(labels) < 2 {
		return Statement{}
	}
	first, last := sums[0]["rows"], sums[len(sums)-1]["rows"]
	c := change(first, last)
	text := fmt.Sprintf("Rides %s from %s (%s) to %s (%s). These are matched rides, not demand: the data holds no unmet requests.",
		moved(c), labels[0], count(first), labels[len(labels)-1], count(last))
	return Statement{ID: "volume", Text: text, Value: round(100*c, 1), Unit: UnitChange, Denominator: "rides in " + labels[0],
		SQL: month.SQL, Cells: month.Where, Chart: ChartLine, Points: linePoints(month, func(c Cell) float64 { return c.N["rows"] }), Size: abs(c) + 0.5}
}

func tripPayment(p Plan, month Cells, labels []string, sums []map[string]float64) Statement {
	if p.Card == "" || len(labels) < 2 {
		return Statement{}
	}
	share := func(m map[string]float64) float64 { return m["card"] / max(m["rows"], 1) }
	first, last := share(sums[0]), share(sums[len(sums)-1])
	text := fmt.Sprintf("Card payments went from %s of rides in %s to %s in %s; cash went from %s to %s.",
		pct(first), labels[0], pct(last), labels[len(labels)-1], pct(sums[0]["cash"]/sums[0]["rows"]), pct(sums[len(sums)-1]["cash"]/sums[len(sums)-1]["rows"]))
	return Statement{ID: "payment", Text: text, Value: round(100*last, 1), Unit: UnitShare, Denominator: "rides in " + labels[len(labels)-1],
		SQL: month.SQL, Cells: month.Where, Chart: ChartLine, Points: linePoints(month, func(c Cell) float64 { return c.N["card"] / max(c.N["rows"], 1) }),
		Size: abs(last - first)}
}

func tripFare(p Plan, month Cells, labels []string, sums []map[string]float64, digests map[string]Centroids, dsql string) Statement {
	if len(labels) < 2 || p.Amount == "" || p.Distance == "" {
		return Statement{}
	}
	fd, sd := "s_"+p.Amount, "s_"+p.Distance
	rate := func(m map[string]float64) float64 { return m[fd] / max(m[sd], 1) }
	first, last := rate(sums[0]), rate(sums[len(sums)-1])
	text := fmt.Sprintf("Fare per mile, the sum of %s over the sum of %s on clean rows, went from %s in %s to %s in %s.",
		words(p.Amount), words(p.Distance), money(first), labels[0], money(last), labels[len(labels)-1])
	if med, ok := digests[p.Amount].Quantile(0.5); ok {
		p99, _ := digests[p.Amount].Quantile(0.99)
		text += fmt.Sprintf(" The median fare is %s and the 99th percentile %s.", money(med), money(p99))
	}
	return Statement{ID: "fare_per_mile", Text: text, Value: round(last, 2), Unit: UnitPerMile, Denominator: "the sum of " + words(p.Distance) + " in " + labels[len(labels)-1],
		SQL: month.SQL + ";\n" + dsql, Cells: month.Where, Chart: ChartLine, Points: linePoints(month, func(c Cell) float64 { return c.N[fd] / max(c.N[sd], 1) }),
		Size: abs(change(first, last))}
}

func speed(c Cell, p Plan) float64 {
	return c.N["s_"+p.Distance] * secondsPerHour / max(c.N["s_"+clean.Duration], 1)
}

func tripHours(p Plan, hours Cells) []Statement {
	var weekday []Cell
	var total float64
	for _, c := range hours.Rows {
		if len(c.Key) == 2 && c.Key[1] == "weekday" {
			weekday = append(weekday, c)
			total += c.N["rows"]
		}
	}
	if len(weekday) < 2 || total == 0 {
		return nil
	}
	slow := slices.MinFunc(weekday, func(a, b Cell) int { return cmp.Compare(speed(a, p), speed(b, p)) })
	fast := slices.MaxFunc(weekday, func(a, b Cell) int { return cmp.Compare(speed(a, p), speed(b, p)) })
	busy := slices.MaxFunc(weekday, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	bars := make([]Point, 0, len(weekday))
	rides := make([]Point, 0, len(weekday))
	for _, c := range weekday {
		bars = append(bars, Point{c.Key[0] + ":00", round(speed(c, p), 2)})
		rides = append(rides, Point{c.Key[0] + ":00", c.N["rows"]})
	}
	speedText := fmt.Sprintf("On weekdays, trips move at %.1f mph at %s:00 against %.1f mph at %s:00 (sum of distance over sum of duration). This is taxi trip speed, not road speed.",
		speed(slow, p), slow.Key[0], speed(fast, p), fast.Key[0])
	busyText := fmt.Sprintf("%s:00 is the busiest weekday hour with %s of weekday rides (%s of %s). These are matched rides, not demand.",
		busy.Key[0], pct(busy.N["rows"]/total), count(busy.N["rows"]), count(total))
	busyStatement := Statement{ID: "busy_hours", Text: busyText, Value: round(100*busy.N["rows"]/total, 2), Unit: UnitShare, Denominator: "weekday rides",
		SQL: hours.SQL, Cells: hours.Where, Chart: ChartBar, Points: rides, Size: busy.N["rows"] / total * 2}
	if p.Distance == "" {
		return []Statement{busyStatement}
	}
	return []Statement{
		{ID: "speed_by_hour", Text: speedText, Value: round(speed(slow, p), 1), Unit: UnitMph, Denominator: "weekday rides at " + slow.Key[0] + ":00",
			SQL: hours.SQL, Cells: hours.Where, Chart: ChartBar, Points: bars, Size: abs(change(speed(fast, p), speed(slow, p)))},
		busyStatement,
	}
}

type place struct {
	id          string
	rides       float64
	day, night  Cell
	day1, nite1 bool
}

// groupPlaces sums the weekday cells of each place, keeping its day and night cells.
func groupPlaces(places Cells) (all []*place, total float64) {
	by := map[string]*place{}
	for _, c := range places.Rows {
		if len(c.Key) != 3 || c.Key[1] != "weekday" || c.Key[0] == "" {
			continue
		}
		pl := by[c.Key[0]]
		if pl == nil {
			pl = &place{id: c.Key[0]}
			by[c.Key[0]] = pl
			all = append(all, pl)
		}
		pl.rides += c.N["rows"]
		total += c.N["rows"]
		switch c.Key[2] {
		case "day":
			pl.day, pl.day1 = c, true
		case "night":
			pl.night, pl.nite1 = c, true
		}
	}
	slices.SortFunc(all, func(a, b *place) int { return cmp.Or(cmp.Compare(b.rides, a.rides), strings.Compare(a.id, b.id)) })
	return all, total
}

// slowestBusy is the slowest of the busiest places by day, with enough rides by day and at night to compare.
func slowestBusy(p Plan, top []*place) *place {
	var slow *place
	if p.Distance == "" {
		return nil
	}
	for _, pl := range top {
		if pl.day1 && pl.nite1 && pl.day.N["rows"] >= MinPlaceRides && (slow == nil || speed(pl.day, p) < speed(slow.day, p)) {
			slow = pl
		}
	}
	return slow
}

func tripPlaces(p Plan, places Cells, names PlaceNames) []Statement {
	all, total := groupPlaces(places)
	if len(all) < TopPlaces || total == 0 {
		return nil
	}
	var top float64
	bars := make([]Point, 0, TopPlaces)
	for _, pl := range all[:TopPlaces] {
		top += pl.rides
		bars = append(bars, Point{placeBar(p, names, pl.id), pl.rides})
	}
	text := fmt.Sprintf("The top %d of %d %s hold %s of weekday rides (%s of %s).", TopPlaces, len(all), placesWord(p, len(names) > 0), pct(top/total), count(top), count(total))
	if slow := slowestBusy(p, all[:TopPlaces]); slow != nil {
		text += fmt.Sprintf(" The slowest of them, %s, moves at %.1f mph by day (7:00 to 18:59) and %.1f mph at night (0:00 to 5:59).",
			placeLabel(p, names, slow.id), speed(slow.day, p), speed(slow.night, p))
	}
	return []Statement{{ID: "places", Text: text, Value: round(100*top/total, 1), Unit: UnitShare, Denominator: "weekday rides",
		SQL: places.SQL, Cells: places.Where, Chart: ChartBar, Points: bars, Size: top / total}}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
