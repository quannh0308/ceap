package findings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// BlobStore keeps the card with the home.
type BlobStore interface {
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
	GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error)
}

// RunLister lists the finder run records of a dataset version.
type RunLister interface {
	ListModelRuns(ctx context.Context, dataset string, version int) ([]json.RawMessage, error)
}

const sk = "FINDINGS"

// Key is where the card of a dataset is kept; one item per dataset, rewritten on each refresh.
func Key(dataset string) string { return "FINDINGS#" + dataset }

var safeID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// ReadRuns decodes the run records of a version; a record it cannot read is left out.
func ReadRuns(ctx context.Context, l RunLister, dataset string, version int) ([]Run, error) {
	raw, err := l.ListModelRuns(ctx, dataset, version)
	if err != nil {
		return nil, fmt.Errorf("list the finder runs of %s v%d: %w", dataset, version, err)
	}
	out := make([]Run, 0, len(raw))
	for _, body := range raw {
		var r Run
		if json.Unmarshal(body, &r) == nil && r.Finder != "" && safeID.MatchString(r.RunID) {
			if r.Finder == recordIdeas {
				r.Finder = Ideas
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// ReadOutputs reads the rows each passed finder run wrote. A table that is not there yet reads as empty.
func ReadOutputs(ctx context.Context, q readout.QueryRunner, dataset string, version int, runs []Run) (Outputs, error) {
	var out Outputs
	var errs []error
	for _, r := range Newest(runs) {
		if !r.Passed() || !safeID.MatchString(dataset) {
			continue
		}
		rows, err := q.RunQuery(ctx, outputSQL(dataset, version, r), nil)
		if err != nil {
			errs = append(errs, fmt.Errorf("read %s of %s v%d: %w", r.Finder, dataset, version, err))
			continue
		}
		readRows(&out, r.Finder, rows)
	}
	return out, errors.Join(errs...)
}

func table(dataset, finder string) string {
	if finder == Ideas {
		return fmt.Sprintf(`"ds_%s__hypotheses"`, dataset)
	}
	return fmt.Sprintf(`"ds_%s__find_%s"`, dataset, finder)
}

func outputSQL(dataset string, version int, r Run) string {
	where := fmt.Sprintf("WHERE _dataset_version = %d AND run_id = '%s' AND judge_passed", version, r.RunID)
	t := table(dataset, r.Finder)
	switch r.Finder {
	case Forecast:
		return fmt.Sprintf(`SELECT measure, series, CAST(at AS varchar), value, count(*) OVER (), CAST(min(at) OVER () AS varchar), CAST(max(at) OVER () AS varchar) FROM %s %s AND (peak OR grain = 'element_day') AND method = 'xgboost' AND band = '1-7' ORDER BY peak DESC, (measure = '%s' AND (series IN (%s) OR regexp_like(series, '[a-z]'))) DESC, series = 'TMAX' DESC, value DESC LIMIT 1`, t, where, readingMeasure, cube.KnownElements())
	case Segments:
		return fmt.Sprintf(`SELECT entity_kind, coalesce(name, ''), size FROM %s %s AND row_kind = 'group' ORDER BY size DESC LIMIT 12`, t, where)
	case Anomalies:
		return fmt.Sprintf(`SELECT row_kind, series, at, entity_kind, value, expected, flagged, eligible, label_share, c, basis FROM (SELECT row_kind, coalesce(series, '') AS series, coalesce(CAST(at AS varchar), '') AS at, coalesce(entity_kind, '') AS entity_kind, value, expected, flagged, eligible, label_share, count(*) OVER (PARTITION BY row_kind) AS c, coalesce(entity_key, '') AS basis, row_number() OVER (PARTITION BY row_kind ORDER BY score DESC NULLS LAST, flagged DESC NULLS LAST) AS n FROM %s %s AND row_kind IN ('time', 'entity_summary', 'time_summary')) WHERE n = 1`, t, where)
	case Changes:
		return fmt.Sprintf(`WITH base AS (SELECT row_kind, measure, grain, CAST(at AS varchar) AS at, before, after, coalesce(dimension, '') AS dimension, coalesce(value, '') AS value, part FROM %s %s AND row_kind IN ('change', 'count_part')), points AS (SELECT *, coalesce(lag(at) OVER (PARTITION BY measure, grain ORDER BY at), '') AS since, coalesce(lead(at) OVER (PARTITION BY measure, grain ORDER BY at), '') AS until FROM base WHERE row_kind = 'change'), biggest AS (SELECT * FROM (SELECT *, at >= CAST(date_add('year', -1, CAST(max(at) OVER () AS timestamp)) AS varchar) AS recent FROM points) ORDER BY recent DESC, abs(after - before) / nullif(abs(before), 0) DESC NULLS LAST LIMIT 1) SELECT row_kind, measure, grain, at, before, after, dimension, value, part, since, until FROM biggest UNION ALL (SELECT b.*, '', '' FROM base b JOIN biggest c ON b.at = c.at AND b.measure = c.measure WHERE b.row_kind = 'count_part' ORDER BY abs(b.part) DESC LIMIT 1)`, t, where)
	default:
		return fmt.Sprintf(`SELECT text FROM %s %s AND verdict = 'held' AND novel ORDER BY abs(effect) DESC LIMIT 4`, t, where)
	}
}

func readRows(out *Outputs, finder string, rows []readout.Row) {
	switch finder {
	case Forecast:
		out.Peak = readPeak(rows)
	case Segments:
		for _, r := range rows {
			if len(r) >= 3 {
				out.Groups = append(out.Groups, Group{Kind: r[0], Name: r[1], Size: int64(readFloat(r[2]))})
			}
		}
	case Anomalies:
		out.Unusual = readUnusual(rows)
	case Changes:
		out.Change = readChange(rows)
	default:
		for _, r := range rows {
			if len(r) >= 1 && strings.TrimSpace(r[0]) != "" {
				out.Ideas = append(out.Ideas, r[0])
			}
		}
	}
}

func readPeak(rows []readout.Row) *Peak {
	if len(rows) == 0 || len(rows[0]) < 5 {
		return nil
	}
	r := rows[0]
	p := &Peak{Measure: r[0], Series: r[1], At: readTime(r[2]), Value: readFloat(r[3]), Peaks: int64(readFloat(r[4]))}
	if len(r) >= 7 {
		p.First, p.Last = readTime(r[5]), readTime(r[6])
	}
	return p
}

func readUnusual(rows []readout.Row) *Unusual {
	u := &Unusual{}
	for _, r := range rows {
		if len(r) < 10 {
			continue
		}
		switch r[0] {
		case "time":
			u.HasTime, u.Series, u.At, u.Value, u.Expected, u.TimeFlags = true, r[1], readTime(r[2]), readFloat(r[4]), readFloat(r[5]), int64(readFloat(r[9]))
			u.Falls = len(r) > 10 && r[10] == fallsBasis
		case "time_summary":
			u.Grain = r[1]
		case "entity_summary":
			u.HasEntity, u.EntityKind, u.Flagged, u.Eligible = true, r[3], int64(readFloat(r[6])), int64(readFloat(r[7]))
			u.LabelShare, u.HasLabels = readFloat(r[8]), r[8] != ""
		}
	}
	return u
}

func readChange(rows []readout.Row) *Change {
	var c *Change
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		switch r[0] {
		case "change":
			if c == nil {
				c = &Change{}
			}
			c.Measure, c.Grain, c.At, c.Before, c.After = r[1], r[2], readTime(r[3]), readFloat(r[4]), readFloat(r[5])
			c.Since, c.Until = readWindow(r)
		case "count_part":
			if c == nil {
				c = &Change{}
			}
			c.Dimension, c.Part, c.PartValue, c.HasPart = r[6], r[7], readFloat(r[8]), true
		}
	}
	if c != nil && c.At.IsZero() {
		return nil
	}
	return c
}

// readWindow is the neighbour change points a change row carries, when it carries them.
func readWindow(r readout.Row) (since, until time.Time) {
	if len(r) < 11 {
		return time.Time{}, time.Time{}
	}
	return readTime(r[9]), readTime(r[10])
}

func readFloat(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

// readTime reads the start of an Athena timestamp or date: "2015-11-24 18:00:00.000 UTC" or "2015-09-01".
func readTime(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", time.DateOnly} {
		if len(s) >= len(layout) {
			if t, err := time.Parse(layout, s[:len(layout)]); err == nil {
				return t
			}
		}
	}
	return time.Time{}
}

// Store writes the card of a dataset with the home.
func Store(ctx context.Context, b BlobStore, f Findings, at time.Time) error {
	f.BuiltAt = at.UTC().Format(time.RFC3339)
	body, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode the findings of %s: %w", f.Dataset, err)
	}
	return b.PutBlob(ctx, Key(f.Dataset), sk, body, at)
}

// Read reads the stored card of a dataset; a card of another version than the shown one reads as none.
func Read(ctx context.Context, b BlobStore, dataset string, version int) (Findings, bool, error) {
	body, ok, err := b.GetBlob(ctx, Key(dataset), sk)
	if err != nil || !ok {
		return Findings{}, false, err
	}
	var f Findings
	if err := json.Unmarshal(body, &f); err != nil {
		return Findings{}, false, fmt.Errorf("decode the findings of %s: %w", dataset, err)
	}
	return f, f.Version == version, nil
}
