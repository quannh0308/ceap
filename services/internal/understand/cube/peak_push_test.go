package cube

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var peakOrigin = time.Date(2016, 12, 1, 0, 0, 0, 0, time.UTC)

func peakAt(day, hour int) time.Time {
	return peakOrigin.AddDate(0, 0, day).Add(time.Duration(hour) * time.Hour)
}

func peakPoints() []ForecastPoint {
	var out []ForecastPoint
	add := func(zone string, day, hour int, rides float64, peak bool) {
		out = append(out, ForecastPoint{Zone: zone, At: peakAt(day, hour), Rides: rides, Low: rides * 0.8, High: rides * 1.2, Speed: 9, Peak: peak,
			Origin: peakOrigin, Method: "xgboost", JudgePassed: true})
	}
	add("237", 0, 18, 900, true)
	add("237", 0, 19, 880, true) // one hour after the 18:00 peak in the same zone: left out
	add("237", 0, 21, 700, true)
	add("161", 1, 17, 800, true)
	add("161", 1, 9, 400, false) // not a peak
	add("79", 2, 18, 990, true)  // a held-out zone: gets no push
	add("48", 9, 18, 999, true)  // past the 7 days
	for d := 0; d < 7; d++ {
		for i := range 4 {
			add("230", d, 6+i*3, float64(100+d*10+i), true) // more peaks than slots
		}
	}
	return out
}

var peakPairs = []GuidancePair{{Treated: "237", Held: "79"}, {Treated: "161", Held: "162"}, {Treated: "230", Held: "236"}, {Treated: "48", Held: "186"}}

func TestThePeakPushPicksTheBusiestPeaksInPairedZonesTwoHoursApartAndHoldsNoFee(t *testing.T) {
	pp, err := ProposePeakPush(PeakInput{Dataset: "nyc_yellow", Version: 2, Points: peakPoints(), Pairs: peakPairs,
		Names: map[string]string{"237": "Upper East Side South", "79": "East Village"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pp.Slots) != PeakSlots || pp.State != StateProposed || pp.Route != "webhook" || pp.Audience.Label != AudienceLabel {
		t.Fatalf("plan %+v", pp)
	}
	s237 := checkSlots(t, pp.Slots)
	if len(s237) != 2 || s237[0].At.Hour() != 18 || s237[1].At.Hour() != 21 || s237[0].Held != "79" || s237[0].HeldName != "East Village" {
		t.Fatalf("zone 237 slots %+v", s237)
	}
	want := "Heavy traffic expected in Upper East Side South around 18:00. Trips may be slow. Leave earlier or plan another way."
	if s237[0].Text != want || !strings.Contains(pp.Text, "rides expected, not people reached") || !strings.Contains(pp.Text, "No fee is named") {
		t.Fatalf("text %q / %q", s237[0].Text, pp.Text)
	}
	if !strings.HasPrefix(pp.PlanID, "pp-") || len(pp.Control) != 3 || pp.Waits != NoWaits {
		t.Fatalf("plan id %s control %v", pp.PlanID, pp.Control)
	}
	checkAudience(t, pp)
}

// checkSlots fails a slot that is held out, late, not a peak, names a fee or is not sent 45 minutes before its hour,
// and returns zone 237's slots.
func checkSlots(t *testing.T, slots []PeakSlot) []PeakSlot {
	t.Helper()
	var s237 []PeakSlot
	for i := range slots {
		s := slots[i]
		if s.Zone == "79" || s.Zone == "48" || s.Rides == 400 || strings.Contains(s.Text, "fee") || s.FeeLine != "" || !s.SendAt.Equal(s.At.Add(-45*time.Minute)) {
			t.Fatalf("slot %+v", s)
		}
		if s.Zone == "237" {
			s237 = append(s237, s)
		}
	}
	return s237
}

func checkAudience(t *testing.T, pp *PeakPush) {
	t.Helper()
	var sum float64
	for i := range pp.Slots {
		sum += pp.Slots[i].Rides
	}
	if pp.Audience.Rides != sum || pp.Audience.Low >= sum || pp.Audience.High <= sum {
		t.Fatalf("audience %+v sum %v", pp.Audience, sum)
	}
}

func TestAPeakPushNamesAFeeOnlyWhereTheOwnersPolicyCoversTheZoneAndHour(t *testing.T) {
	fee := &PeakFee{Zones: []string{"237"}, Hours: []int{17, 18, 19}, Amount: 2.5, Currency: "USD", From: "2016-12-01", To: "2016-12-31"}
	pp, err := ProposePeakPush(PeakInput{Dataset: "nyc_yellow", Version: 2, Points: peakPoints(), Pairs: peakPairs, Fee: fee, LeadMinutes: 30, Replay: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range pp.Slots {
		covered := s.Zone == "237" && s.At.Hour() == 18
		if covered != (s.FeeLine != "") {
			t.Fatalf("fee line on %s at %s: %q", s.Zone, s.At, s.FeeLine)
		}
		if covered && s.FeeLine != "A peak fee of 2.50 USD applies from 17:00 to 20:00." {
			t.Fatalf("fee line %q", s.FeeLine)
		}
		if !s.SendAt.Equal(s.At.Add(-30 * time.Minute)) {
			t.Fatalf("send at %s for %s", s.SendAt, s.At)
		}
	}
	if !strings.HasPrefix(pp.Text, "Replay, not a test: ") || pp.Label != ReplayLabel {
		t.Fatalf("a replay %q", pp.Text)
	}
	if _, err := ProposePeakPush(PeakInput{Points: peakPoints(), Pairs: peakPairs, LeadMinutes: 10}); err == nil {
		t.Fatal("a 10-minute lead passed")
	}
	if _, err := ProposePeakPush(PeakInput{Points: peakPoints()}); !errors.Is(err, ErrNoPeaks) {
		t.Fatalf("no pairs: %v", err)
	}
}

func TestThePushTextCheckRefusesFeeWordsWithoutACoveringPolicy(t *testing.T) {
	at := peakAt(0, 18)
	fee := &PeakFee{Zones: []string{"237"}, Hours: []int{18}, Amount: 1, Currency: "USD", To: "2016-11-30"}
	for _, text := range []string{"Zone 237 around 18:00: a surcharge applies.", "Zone 237 around 18:00: prices rise.", "Zone 237 around 18:00: expect a surge."} {
		if err := CheckPushText(text, "237", "Zone 237", at, nil); err == nil {
			t.Fatalf("no policy passed %q", text)
		}
		if err := CheckPushText(text, "237", "Zone 237", at, fee); err == nil {
			t.Fatalf("a policy that ended before the day passed %q", text)
		}
	}
	fee.To = ""
	if err := CheckPushText("Zone 237 around 18:00: a peak fee applies.", "237", "Zone 237", at, fee); err != nil {
		t.Fatal(err)
	}
	if err := CheckPushText("Traffic is heavy around 18:00.", "237", "Zone 237", at, nil); err == nil {
		t.Fatal("a reworded text that lost its zone passed")
	}
	if err := CheckPushText("Zone 237 is busy tonight.", "237", "Zone 237", at, nil); err == nil {
		t.Fatal("a reworded text that lost its hour passed")
	}
}

func TestAPeakFeePolicyCEAPCannotReadIsRefused(t *testing.T) {
	good := PeakFee{Zones: []string{"237"}, Hours: []int{18}, Amount: 2, Currency: "USD"}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []PeakFee{
		{Hours: []int{18}, Amount: 2, Currency: "USD"},
		{Zones: []string{"x"}, Hours: []int{18}, Amount: 2, Currency: "USD"},
		{Zones: []string{"237"}, Hours: []int{24}, Amount: 2, Currency: "USD"},
		{Zones: []string{"237"}, Hours: []int{18}, Amount: -1, Currency: "USD"},
		{Zones: []string{"237"}, Hours: []int{18}, Amount: 2, Currency: "dollars"},
		{Zones: []string{"237"}, Hours: []int{18}, Amount: 2, Currency: "USD", From: "2016-13-01"},
		{Zones: []string{"237"}, Hours: []int{18}, Amount: 2, Currency: "USD", From: "2016-12-02", To: "2016-12-01"},
	} {
		if bad.Validate() == nil {
			t.Fatalf("passed %+v", bad)
		}
	}
}

func TestTheForecastRowsReadIntoPoints(t *testing.T) {
	sql := PeakSQL("nyc_yellow", 2)
	if !strings.Contains(sql, `"ds_nyc_yellow__find_forecast"`) || !strings.Contains(sql, "_dataset_version = 2") || !strings.Contains(sql, "band = '1-7'") {
		t.Fatalf("sql %s", sql)
	}
	pts := ReadForecast([][]string{
		{"237.0", "2016-12-01 18:00:00.000000", "151", "132", "168", "8.5", "true", "2016-12-01 00:00:00.000000", "xgboost", "true"},
		{"bad", "2016-12-01 18:00:00", "1", "1", "1", "1", "true", "2016-12-01 00:00:00", "xgboost", "true"},
		{"161", "not a time", "1", "1", "1", "1", "true", "", "", ""},
		{"161"},
	})
	if len(pts) != 1 || pts[0].Zone != "237" || pts[0].Rides != 151 || !pts[0].Peak || !pts[0].At.Equal(peakAt(0, 18)) || !pts[0].Origin.Equal(peakOrigin) {
		t.Fatalf("points %+v", pts)
	}
}

func TestAnAcceptedPeakPushReadsPairDifferencesAndStopsWhenRidesFall(t *testing.T) {
	pp, err := ProposePeakPush(PeakInput{Dataset: "nyc_yellow", Version: 2, Points: peakPoints(), Pairs: peakPairs})
	if err != nil {
		t.Fatal(err)
	}
	var fc []ForecastPoint
	var after []ZoneHour
	for _, s := range pp.Slots {
		fc = append(fc, ForecastPoint{Zone: s.Zone, At: s.At, Rides: 100, Speed: 10}, ForecastPoint{Zone: s.Held, At: s.At, Rides: 100, Speed: 10})
		after = append(after, ZoneHour{Zone: s.Zone, At: s.At, Rides: 80, Speed: 11}, ZoneHour{Zone: s.Held, At: s.At, Rides: 100, Speed: 10})
	}
	r := ReadPeakPush(*pp, fc, after, "")
	if r.Rides.Pairs != 3 || r.Rides.EffectPct != -20 || !r.Rides.Stopped || r.Speed.EffectPct != 10 || r.Waits != NoWaits {
		t.Fatalf("reads %+v", r)
	}
	if r := ReadPeakPush(*pp, fc, nil, ""); r.Rides.Pairs != 0 {
		t.Fatalf("no new data %+v", r.Rides)
	}
	acts := LeadWith([]BusinessAction{{ID: "keep", Rank: 1}, {ID: pp.PlanID, Rank: 2}}, pp.Action())
	if len(acts) != 2 || acts[0].ID != pp.PlanID || acts[0].Rank != 1 || acts[1].ID != "keep" || acts[1].Rank != 2 || acts[0].Effect != EffectUnknown {
		t.Fatalf("actions %+v", acts)
	}
}

func TestTheRiskyMerchantWarningPicksAHighFraudCodeAndNeverSaysStolen(t *testing.T) {
	rates := []MerchantRate{{MCC: "5045", Rows: 10377, Fraud: 5837}, {MCC: "5411", Rows: 3000000, Fraud: 9000}, {MCC: "4829", Rows: 100, Fraud: 19},
		{MCC: "5812", Rows: 20000000, Fraud: 90000}}
	m, overall, err := PickRiskyMerchant(rates, true)
	if err != nil || m.MCC != "5045" {
		t.Fatalf("picked %+v %v", m, err)
	}
	if _, _, err := PickRiskyMerchant(rates, false); !errors.Is(err, ErrNoRiskyMerchant) {
		t.Fatalf("a failed finder judge %v", err)
	}
	if _, _, err := PickRiskyMerchant(rates[1:], true); !errors.Is(err, ErrNoRiskyMerchant) {
		t.Fatalf("only a code under 20 fraud rows over the bar %v", err)
	}
	w, err := ProposeRiskyMerchant("card_history", 8, m, overall, 412, true, MerchantSQL("card_history", 8, "mcc", "is_fraud"))
	if err != nil {
		t.Fatal(err)
	}
	if w.Message != "We saw unusual activity at some computer and software sellers. Check your recent payments and tell us if one is not yours." {
		t.Fatalf("message %q", w.Message)
	}
	if w.Holdout != 0.5 || w.State != StateProposed || w.Share != 56.25 || w.Synthetic == "" || !strings.Contains(w.Text, "412 cards") || !strings.Contains(w.SQL, `GROUP BY 1`) {
		t.Fatalf("warning %+v", w)
	}
	if a := w.Action(); a.ID != w.PlanID || a.Kind != KindRoute || a.Strength != StrengthObserved || CheckWarningText(w.Message) != nil {
		t.Fatalf("action %+v", a)
	}
}

func TestAWarningNeverSaysStolenAndShowsCardsMasked(t *testing.T) {
	if CheckWarningText("Your card was stolen at a seller.") == nil {
		t.Fatal("a stolen card passed")
	}
	if MerchantType("1234") != "sellers with merchant code 1234" || MaskCard("4521789") != "••89" || MaskCard("7") != "••" {
		t.Fatal("type or mask")
	}
	if got := ReadMerchants([][]string{{"5045", "10377", "5837"}, {"", "1", "1"}, {"x"}}); len(got) != 1 || got[0].Fraud != 5837 {
		t.Fatalf("read %+v", got)
	}
}
