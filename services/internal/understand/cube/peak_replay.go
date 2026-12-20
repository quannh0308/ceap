package cube

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// ReplayFinder names a forecast replay's run records and output table, so a replay never changes the shown forecast.
	ReplayFinder = "forecast_replay"

	ReplayNone        = "none"
	ReplayForecasting = "forecasting"
	ReplayFailed      = "failed"
	ReplayNoPeaks     = "no_peaks"
	ReplaySent        = "sent"
)

var replayRunID = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

// ReplaySlot is one pushed zone-hour of a replay with its held-out twin: what the replay forecast said and what the
// data holds for that hour.
type ReplaySlot struct {
	Zone         string    `json:"zone"`
	Name         string    `json:"name"`
	At           time.Time `json:"at"`
	Forecast     float64   `json:"forecast"`
	Actual       float64   `json:"actual"`
	Held         string    `json:"held"`
	HeldName     string    `json:"heldName"`
	HeldForecast float64   `json:"heldForecast"`
	HeldActual   float64   `json:"heldActual"`
}

// PeakReplay is the peak push of a past window: a forecast that knew the data up to Origin, the plan built from it,
// sent only to a test topic, and the days after the origin read as what happened. No push reached anyone, so it
// shows the plan and how it is read, never an effect.
type PeakReplay struct {
	State     string       `json:"state"`
	Label     string       `json:"label"`
	Origin    string       `json:"origin,omitempty"`
	RunID     string       `json:"runId,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	Plan      *PeakPush    `json:"plan,omitempty"`
	Slots     []ReplaySlot `json:"slots,omitempty"`
	Rides     *TestRead    `json:"rides,omitempty"`
	Speed     *TestRead    `json:"speed,omitempty"`
	Topic     string       `json:"topic,omitempty"`
	MessageID string       `json:"messageId,omitempty"`
	Text      string       `json:"text,omitempty"`
	StartedAt string       `json:"startedAt,omitempty"`
	SentAt    string       `json:"sentAt,omitempty"`
	SQL       string       `json:"sql,omitempty"`
	AfterSQL  string       `json:"afterSql,omitempty"`
}

// ReplayForecastTable is the output table of a family's forecast replays.
func ReplayForecastTable(dataset string) string { return "ds_" + dataset + "__find_" + ReplayFinder }

// ReplayPeakSQL reads the first band of one replay run, as PeakSQL reads the shown forecast.
func ReplayPeakSQL(dataset string, version int, runID string) (string, error) {
	if !replayRunID.MatchString(runID) {
		return "", fmt.Errorf("a replay run id is lower-case letters, digits and dashes, got %q", runID)
	}
	return peakSQL(ReplayForecastTable(dataset), version, "'"+runID+"'"), nil
}

// AfterSQL reads what happened in the zone-hours of a peak push, in its pushed and held-out zones, from the same cube
// cells the forecast read: rides, trip miles and trip seconds per zone-hour.
func AfterSQL(p Plan, pp *PeakPush) string {
	zones, days := map[string]bool{}, map[string]bool{}
	for i := range pp.Slots {
		s := &pp.Slots[i]
		zones[s.Zone], zones[s.Held], days[s.At.UTC().Format(time.DateOnly)] = true, true, true
	}
	distance := "CAST(NULL AS double)"
	if p.Distance != "" {
		distance = fmt.Sprintf("element_at(sums, '%s')", strings.ReplaceAll(p.Distance, "'", "''"))
	}
	return fmt.Sprintf(`SELECT place, day, hour, sum(rows), sum(%s), sum(coalesce(element_at(sums, '_duration'), element_at(sums, 'duration_minutes') * 60)) `+
		`FROM %q WHERE _dataset_version = %d AND grain = 'place_hour_day' AND place IN (%s) AND day IN (%s) GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`,
		distance, "ds_"+p.Dataset+TableSuffix, p.Version, quoted(zones), quoted(days))
}

func quoted(set map[string]bool) string {
	keys := slices.Sorted(maps.Keys(set))
	for i, k := range keys {
		keys[i] = "'" + strings.ReplaceAll(k, "'", "''") + "'"
	}
	return strings.Join(keys, ", ")
}

// ReadAfter reads AfterSQL's rows into zone-hours; speed is miles per hour of trip time, as the forecast reads it.
func ReadAfter(rows [][]string) []ZoneHour {
	var out []ZoneHour
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		day, err := time.Parse(time.DateOnly, r[1])
		if err != nil {
			continue
		}
		h := ZoneHour{Zone: strings.TrimSuffix(r[0], ".0"), At: day.Add(time.Duration(mustFloat(r[2])) * time.Hour), Rides: mustFloat(r[3])}
		if sec := mustFloat(r[5]); sec > 0 {
			h.Speed = mustFloat(r[4]) * 3600 / sec
		}
		out = append(out, h)
	}
	return out
}

// ReadReplay reads a replay plan against what happened: each slot's forecast and actual rides for both zones, and the
// pair reads labelled "replay, not a test".
func ReadReplay(r *PeakReplay, forecast []ForecastPoint, after []ZoneHour) {
	fc, act := map[string]float64{}, map[string]float64{}
	for i := range forecast {
		fc[slotKey(forecast[i].Zone, forecast[i].At)] = forecast[i].Rides
	}
	for _, a := range after {
		act[slotKey(a.Zone, a.At)] = a.Rides
	}
	r.Slots = r.Slots[:0]
	for i := range r.Plan.Slots {
		s := &r.Plan.Slots[i]
		r.Slots = append(r.Slots, ReplaySlot{Zone: s.Zone, Name: s.Name, At: s.At, Forecast: round(fc[slotKey(s.Zone, s.At)], 1), Actual: act[slotKey(s.Zone, s.At)],
			Held: s.Held, HeldName: s.HeldName, HeldForecast: round(fc[slotKey(s.Held, s.At)], 1), HeldActual: act[slotKey(s.Held, s.At)]})
	}
	reads := ReadPeakPush(*r.Plan, forecast, after, StrengthObserved)
	r.Rides, r.Speed = &reads.Rides, &reads.Speed
	r.Text = replayWords(r)
}

func replayWords(r *PeakReplay) string {
	var pushed, pushedFc, held, heldFc float64
	for _, s := range r.Slots {
		pushed, pushedFc, held, heldFc = pushed+s.Actual, pushedFc+s.Forecast, held+s.HeldActual, heldFc+s.HeldForecast
	}
	origin, _ := time.Parse(time.DateOnly, r.Origin)
	first, last := r.Slots[0].At, r.Slots[len(r.Slots)-1].At
	text := fmt.Sprintf("%s: the forecast knew the data up to %s and picked %d peak zone-hours from %s to %s; the data after %s is read as what happened. "+
		"No push reached anyone: the plan went only to the test topic. The pushed zones had %s rides against %s forecast, the held-out zones %s against %s.",
		sentence(ReplayLabel), origin.Format("2 Jan 2006"), len(r.Slots), first.Format("Mon 2 Jan 2006 15:04"), last.Format("Mon 2 Jan 2006 15:04"),
		origin.Format("2 Jan 2006"), fmtN(pushed, 0), fmtN(pushedFc, 0), fmtN(held, 0), fmtN(heldFc, 0))
	if rd := r.Rides; rd != nil && rd.Pairs > 1 {
		text += fmt.Sprintf(" Pushed less held out, against forecast: %s points, 95%% interval %s to %s, over %d pairs. No push was sent, so this is no effect.",
			signedPts(rd.EffectPct), signedPts(rd.LowPct), signedPts(rd.HighPct), rd.Pairs)
	}
	return text
}
