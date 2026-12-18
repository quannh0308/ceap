package cube

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	SourceWeather    = "weather_central_park"
	SourceZones      = "taxi_zones"
	SourceNeighbours = "taxi_zone_neighbours"
	SourceForHire    = "fhv_trips"
	SourcePointZone  = "point_to_zone"
	SourceHolidays   = "us_holidays"

	LoadImport = "import"
	LoadTable  = "table"

	EnrichProposed = "proposed"
	EnrichLoading  = "loading"
	EnrichLoaded   = "loaded"
	EnrichFailed   = "failed"

	EnrichPrefix = "ENRICH#"
	EnrichSK     = "SOURCE"

	nycTerms = "https://www.nyc.gov/main/terms-of-use"
	tlcPage  = "https://www.nyc.gov/site/tlc/about/tlc-trip-record-data.page"
	// holidayLaw is the federal holiday law, 5 U.S.C. 6103. A work of the US government is in the public domain.
	holidayLaw = "https://uscode.house.gov/view.xhtml?req=granuleid:USC-prelim-title5-section6103&num=0&edition=prelim"
	// MaxDimensionRows is the largest table a join broadcasts; a larger source joins on its own aggregate.
	MaxDimensionRows = 10_000_000
)

// ErrNoLicense is a source CEAP refuses: it joins nothing it may not use.
var ErrNoLicense = errors.New("an enrichment source needs a license")

var (
	namedLicenses = []string{"public domain", "CC0-1.0", "CC-BY-4.0", "ODbL-1.0", "PDDL-1.0"}
	sourceID      = regexp.MustCompile(`^[a-z][a-z0-9_]{1,39}$`)
	isoDate       = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Source is one outside table CEAP may join to a family's cube: where it comes from, the license and terms it is
// used under, its join key, the dates it covers and how often it changes.
type Source struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	License string   `json:"license"`
	Terms   string   `json:"terms,omitempty"`
	Key     string   `json:"key"`
	From    string   `json:"from,omitempty"`
	To      string   `json:"to,omitempty"`
	Refresh string   `json:"refresh"`
	Size    string   `json:"size"`
	Rows    int64    `json:"rows"`
	Shape   string   `json:"shape"`
	Load    string   `json:"load"`
	URL     string   `json:"url,omitempty"`
	URLs    []string `json:"urls,omitempty"`
	Bucket  string   `json:"bucket,omitempty"`
	Prefix  string   `json:"prefix,omitempty"`
	Include string   `json:"include,omitempty"`
	Dataset string   `json:"dataset,omitempty"`
	Unlocks string   `json:"unlocks"`
	CostUSD float64  `json:"costUsd"`
	Checked string   `json:"checked,omitempty"`
	// Join names the source's columns the join reads: the place id and the time, as the load names them.
	Join map[string]string `json:"join,omitempty"`
}

// CheckSource refuses a source CEAP may not join: no license, a license that is neither named, "public domain" nor
// a terms page link, no join key or a date range that runs backwards.
func CheckSource(s Source) error {
	if !sourceID.MatchString(s.ID) {
		return fmt.Errorf("source id %q: must match %s", s.ID, sourceID)
	}
	lic := strings.TrimSpace(s.License)
	if lic == "" {
		return fmt.Errorf("%s: %w; give a named license, \"public domain\" or a terms page link", s.ID, ErrNoLicense)
	}
	if !slices.Contains(namedLicenses, lic) && !termsLink(lic) {
		return fmt.Errorf("%s: license %q is not a named license, \"public domain\" or an https terms page link", s.ID, lic)
	}
	if s.Key == "" {
		return fmt.Errorf("%s: a source needs a join key", s.ID)
	}
	for _, d := range []string{s.From, s.To} {
		if d != "" && !isoDate.MatchString(d) {
			return fmt.Errorf("%s: date %q is not YYYY-MM-DD", s.ID, d)
		}
	}
	if s.From != "" && s.To != "" && s.From > s.To {
		return fmt.Errorf("%s: the date range runs backwards, %s to %s", s.ID, s.From, s.To)
	}
	if s.Refresh == "" {
		return fmt.Errorf("%s: a source needs a refresh rule", s.ID)
	}
	return nil
}

func termsLink(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

func forHireURLs() []string {
	var out []string
	for y := 2015; y <= 2016; y++ {
		for m := 1; m <= 12; m++ {
			out = append(out, fmt.Sprintf("https://d37ci6vzurychx.cloudfront.net/trip-data/fhv_tripdata_%d-%02d.parquet", y, m))
		}
	}
	return out
}

// Candidates are the outside sources CEAP knows for a shape, each with its record. CEAP proposes one only when a
// ranked question needs it and it raises that question's readiness.
func Candidates(shape string) []Source {
	if shape != ShapeTrip {
		return nil
	}
	return []Source{
		{ID: SourceWeather, Title: "Daily weather, Central Park (GHCN-Daily USW00094728)", License: "public domain", Terms: "https://www.ncei.noaa.gov/pub/data/ghcn/daily/readme.txt",
			Key: "date", From: "2011-01-01", To: "2016-12-31", Refresh: "fixed past range; no refresh", Size: "about 2,192 days, rain and snow per day", Rows: 2192,
			Shape: "daily", Load: LoadImport, Bucket: "noaa-ghcn-pds", Prefix: "csv/by_station/", Include: "USW00094728.csv", Dataset: SourceWeather,
			Unlocks: "rides and trip speed on rain and snow days", CostUSD: 0.75},
		{ID: SourceZones, Title: "TLC taxi zone lookup", License: nycTerms, Terms: tlcPage, Key: "zone id",
			Refresh: "when TLC changes the zones; checked at each load", Size: "265 zones with name and borough", Rows: 265, Shape: "dimension", Load: LoadImport,
			URL: "https://d37ci6vzurychx.cloudfront.net/misc/taxi_zone_lookup.csv", Dataset: SourceZones, Unlocks: "zone names and borough totals", CostUSD: 0.5,
			Join: map[string]string{"place": "location_id"}},
		{ID: SourceNeighbours, Title: "TLC taxi zone polygons, as a table of zones that touch", License: nycTerms, Terms: tlcPage, Key: "zone id pair",
			Refresh: "when TLC changes the zones; checked at each load", Size: "263 polygons, one row per pair of zones that touch", Shape: "dimension", Load: LoadTable,
			URL: "https://d37ci6vzurychx.cloudfront.net/misc/taxi_zones.zip", Unlocks: "test pairs of zones that do not touch", CostUSD: 0.0001},
		{ID: SourceForHire, Title: "TLC for-hire vehicle trip records, 2015 to 2016", License: nycTerms, Terms: tlcPage, Key: "pickup zone id, month",
			From: "2015-01-01", To: "2016-12-31", Refresh: "fixed past range; no refresh", Size: "24 monthly files, 778.6 MB", Shape: "trips", Load: LoadImport,
			URLs: forHireURLs(), Dataset: SourceForHire, Unlocks: "the share of pickups that went to for-hire vehicles", CostUSD: 4,
			Join: map[string]string{"place": "p_ulocation_id", "time": "pickup_datetime"}},
		{ID: SourceHolidays, Title: "US federal holidays by the day they are kept (5 U.S.C. 6103)", License: "public domain", Terms: holidayLaw,
			Key: "date", From: "2011-01-01", To: "2016-12-31", Refresh: "when the law changes; worked out again at each load", Size: "10 or 11 holidays a year",
			Rows: 59, Shape: "daily", Load: LoadTable, Unlocks: "rides and trip speed on public holidays, and weather days with the holidays left out", CostUSD: 0},
		{ID: SourcePointZone, Title: "Point to zone lookup for copies with latitude and longitude", License: nycTerms, Terms: tlcPage, Key: "latitude, longitude",
			Refresh: "with the zone polygons", Size: "263 polygons", Shape: "dimension", Load: LoadTable, URL: "https://d37ci6vzurychx.cloudfront.net/misc/taxi_zones.zip",
			Unlocks: "zones for rows that hold coordinates", CostUSD: 0.5},
	}
}

// CandidateByID is the built-in candidate with this id, for any shape.
func CandidateByID(id string) (Source, bool) { return candidate(ShapeTrip, id) }

func candidateIDs() []string {
	all := Candidates(ShapeTrip)
	out := make([]string, 0, len(all))
	for i := range all {
		out = append(out, all[i].ID)
	}
	return out
}

// Enriched is one source as a family has it: its record, its load state and where the joins read it.
type Enriched struct {
	Source    Source      `json:"source"`
	Status    string      `json:"status"`
	Reason    string      `json:"reason,omitempty"`
	Dataset   string      `json:"dataset,omitempty"`
	Version   int         `json:"version,omitempty"`
	LoadedAt  string      `json:"loadedAt,omitempty"`
	Rows      int64       `json:"rows,omitempty"`
	SHA256    string      `json:"sha256,omitempty"`
	Pairs     [][2]string `json:"pairs,omitempty"`
	Holidays  []Holiday   `json:"holidays,omitempty"`
	Zones     int         `json:"zones,omitempty"`
	StartedBy string      `json:"startedBy,omitempty"`
}

// Ready is whether the joins may read this source.
func (e Enriched) Ready() bool { return e.Status == EnrichLoaded }

func enrichKey(family, id string) (pk, sk string) { return EnrichPrefix + family, EnrichSK + "#" + id }

// ReadEnriched reads every source a family has started loading.
func ReadEnriched(ctx context.Context, b Blobs, family string) (map[string]Enriched, error) {
	out := map[string]Enriched{}
	for _, id := range candidateIDs() {
		pk, sk := enrichKey(family, id)
		body, ok, err := b.GetBlob(ctx, pk, sk)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		var e Enriched
		if err := json.Unmarshal(body, &e); err != nil {
			return nil, fmt.Errorf("decode the source %s of %s: %w", id, family, err)
		}
		out[id] = e
	}
	return out, nil
}

// WriteEnriched keeps a family's source, after CheckSource.
func WriteEnriched(ctx context.Context, b Blobs, family string, e Enriched, now time.Time) error {
	if err := CheckSource(e.Source); err != nil {
		return err
	}
	body, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode the source %s: %w", e.Source.ID, err)
	}
	pk, sk := enrichKey(family, e.Source.ID)
	return b.PutBlob(ctx, pk, sk, body, now)
}

// Fingerprint names the inputs of a run besides the cube: the sources and models it read. A stored run with another
// fingerprint is asked again.
func Fingerprint(enriched map[string]Enriched, models []Model) string {
	parts := make([]string, 0, len(enriched)+len(models))
	for id := range enriched {
		parts = append(parts, fmt.Sprintf("%s:%s:%d", id, enriched[id].Status, enriched[id].Version))
	}
	for i := range models {
		parts = append(parts, fmt.Sprintf("%s:%.4f:%d", models[i].Name, models[i].AUC, models[i].TestRows))
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// Proposal is an enrichment the engine proposes: the source with its record, the ranked questions it unlocks and the
// months it overlaps the dataset.
type Proposal struct {
	Source        Source   `json:"source"`
	Status        string   `json:"status"`
	Reason        string   `json:"reason,omitempty"`
	Unlocks       []Unlock `json:"unlocks"`
	OverlapFrom   string   `json:"overlapFrom,omitempty"`
	OverlapTo     string   `json:"overlapTo,omitempty"`
	OverlapMonths int      `json:"overlapMonths"`
	Dataset       string   `json:"dataset,omitempty"`
	Version       int      `json:"version,omitempty"`
	Rows          int64    `json:"rows,omitempty"`
}

// Unlock is one ranked question a source raises, from the readiness it has without the source to the one it has with it.
type Unlock struct {
	QuestionID string `json:"questionId"`
	Rank       int    `json:"rank"`
	Text       string `json:"text"`
	From       string `json:"from"`
	To         string `json:"to"`
}

// readinessOrder ranks readiness from least to most: a source must move a question up it.
var readinessOrder = map[string]int{CannotAnswer: 0, NeedsEnrichment: 1, NeedsTest: 2, ReadyNow: 3}

// Rises is whether a question's readiness goes up from one value to another.
func Rises(from, to string) bool { return readinessOrder[to] > readinessOrder[from] }

// need is what one question needs from a source and the readiness the source gives it.
type need struct {
	source, with string
}

// propose builds one proposal per source that a ranked question needs and that raises its readiness, with the months
// the source overlaps the data. A source that overlaps no month is not proposed; the reason goes to cannot.
func propose(asked []Asked, needs map[string][]need, enriched map[string]Enriched, months []string, shape string) (out []Proposal, cannot []string) {
	by := map[string]*Proposal{}
	for i := range asked {
		q := &asked[i].Question
		for _, nd := range needs[q.ID] {
			addUnlock(by, q, nd, enriched, months, shape)
		}
	}
	for _, p := range by {
		if p.OverlapMonths == 0 {
			cannot = append(cannot, fmt.Sprintf("%s covers %s to %s, no month of this data, so CEAP does not propose it.", p.Source.Title, p.Source.From, p.Source.To))
			continue
		}
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b Proposal) int {
		return cmp.Or(cmp.Compare(a.Unlocks[0].Rank, b.Unlocks[0].Rank), strings.Compare(a.Source.ID, b.Source.ID))
	})
	return out, cannot
}

// addUnlock adds a question to its source's proposal when the source raises the question's readiness; a loaded
// source keeps its card, read from the readiness the question had without it.
func addUnlock(by map[string]*Proposal, q *Question, nd need, enriched map[string]Enriched, months []string, shape string) {
	s, ok := candidate(shape, nd.source)
	if !ok || CheckSource(s) != nil {
		return
	}
	from := q.Readiness
	e, has := enriched[s.ID]
	if has && e.Ready() {
		from = NeedsEnrichment
	}
	if !Rises(from, nd.with) {
		return
	}
	p := by[s.ID]
	if p == nil {
		p = &Proposal{Source: s, Status: EnrichProposed}
		p.OverlapFrom, p.OverlapTo, p.OverlapMonths = overlap(months, &s)
		if has {
			p.Status, p.Reason, p.Dataset, p.Version, p.Rows = e.Status, e.Reason, e.Dataset, e.Version, e.Rows
		}
		by[s.ID] = p
	}
	p.Unlocks = append(p.Unlocks, Unlock{QuestionID: q.ID, Rank: q.Rank, Text: q.Text, From: from, To: nd.with})
}

func candidate(shape, id string) (Source, bool) {
	all := Candidates(shape)
	i := slices.IndexFunc(all, func(s Source) bool { return s.ID == id })
	if i < 0 {
		return Source{}, false
	}
	return all[i], true
}

// overlap is the first and last month of the data the source covers, and how many months that is; a source with no
// date range covers every month.
func overlap(months []string, s *Source) (from, to string, n int) {
	for _, m := range months {
		if s.From != "" && m < s.From[:7] || s.To != "" && m > s.To[:7] {
			continue
		}
		if from == "" {
			from = m
		}
		to = m
		n++
	}
	return from, to, n
}

// RefreshLoads puts each source's current load state on a stored run, so a run read back never shows an old reason.
func RefreshLoads(qs *Questions, enriched map[string]Enriched) {
	for i := range qs.Enrichments {
		p := &qs.Enrichments[i]
		if e, ok := enriched[p.Source.ID]; ok {
			p.Status, p.Reason, p.Dataset, p.Version, p.Rows = e.Status, e.Reason, e.Dataset, e.Version, e.Rows
		}
	}
}
