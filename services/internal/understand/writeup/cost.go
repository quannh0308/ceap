package writeup

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	avgDays       = 14
	daysInMonth   = 30.4
	underACent    = 0.005
	ServiceGlue   = "glue"
	ServiceAthena = "athena"
	ServiceModels = "bedrock"
	ServiceEmbed  = "embeddings"
	ServiceStore  = "storage"
	jobRunsWords  = "data jobs only, from their runs; runs on spare capacity counted at the full rate"
	jobsOnly      = "data jobs only so far"
)

// NotCounted are the shared parts no writer can split by family, in the owner's words.
var NotCounted = []string{"the API", "the workflows", "CEAP's records", "logs", "data transfer"}

var ledgerAccuracy = map[string]string{ServiceGlue: AccuracyClose, ServiceAthena: AccuracyClose, ServiceModels: AccuracyClose,
	ServiceEmbed: AccuracyRough, ServiceStore: AccuracyRough}

// LedgerDays reads a family's ledger days, oldest first.
type LedgerDays interface {
	ReadDays(ctx context.Context, family string, first, last time.Time) ([]store.CostDay, error)
}

// JobRuns lists a Glue job's runs for a family, newest first: the flows reader's read.
type JobRuns interface {
	ListJobRuns(ctx context.Context, job string, match pipeline.JobMatch) ([]pipeline.JobRun, error)
}

// CostBook reads a family's cost: the quiet day from its runs snapshot and its storage, and the 14-day average from
// the ledger, or from the Glue job runs that name its datasets before the ledger has 14 days.
type CostBook struct {
	Ledger  LedgerDays
	Runs    RunsReader
	Built   BuiltReader
	Jobs    JobRuns
	Members func(ctx context.Context, family string) ([]string, error)
	Stage   string
}

// ReadCost reads the cost of a family as of now.
func (b *CostBook) ReadCost(ctx context.Context, family string, now time.Time) (Cost, error) {
	members, err := b.members(ctx, family)
	if err != nil {
		return Cost{}, err
	}
	days, err := b.ledgerDays(ctx, members, now)
	if err != nil {
		return Cost{}, err
	}
	c := Cost{Days: len(days), NotCounted: slices.Clone(NotCounted), Source: SourceLedger, Accuracy: maps.Clone(ledgerAccuracy)}
	if len(days) >= avgDays {
		c.ByService = byService(days)
	} else if c.ByService, err = b.glueFromJobRuns(ctx, members, now); err != nil {
		return Cost{}, err
	} else {
		c.Source, c.Accuracy = SourceJobRuns, map[string]string{ServiceGlue: AccuracyRough, ServiceStore: AccuracyRough}
	}
	for _, usd := range c.ByService {
		c.Avg14USD += usd / avgDays
	}
	c.QuietDayUSD, err = b.quietDay(ctx, family, days)
	return c, err
}

func (b *CostBook) members(ctx context.Context, family string) ([]string, error) {
	if b.Members == nil {
		return []string{family}, nil
	}
	ids, err := b.Members(ctx, family)
	if err != nil {
		return nil, fmt.Errorf("read the tables of %s: %w", family, err)
	}
	seen := map[string]bool{family: true}
	out := []string{family}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// ledgerDays merges the members' ledger days of the last 14 UTC days, today included, by day.
func (b *CostBook) ledgerDays(ctx context.Context, members []string, now time.Time) (map[string][]store.CostDay, error) {
	out := map[string][]store.CostDay{}
	if b.Ledger == nil {
		return out, nil
	}
	first := now.UTC().AddDate(0, 0, 1-avgDays)
	for _, m := range members {
		days, err := b.Ledger.ReadDays(ctx, m, first, now)
		if err != nil {
			return nil, err
		}
		for _, d := range days {
			out[d.Day] = append(out[d.Day], d)
		}
	}
	return out, nil
}

func byService(days map[string][]store.CostDay) map[string]float64 {
	out := map[string]float64{}
	for _, list := range days {
		for _, d := range list {
			out[ServiceGlue] += d.GlueUSD
			out[ServiceAthena] += d.AthenaUSD
			out[ServiceEmbed] += d.EmbedUSD
			for _, m := range d.Models {
				out[ServiceModels] += m.USD
			}
			for _, s := range d.Storage {
				out[ServiceStore] += s.USD
			}
		}
	}
	return out
}

// glueFromJobRuns sums the last 14 days of Glue runs that name a member, at the standard rate: a run's class is not
// on the job-run list, so Flex runs are counted at the standard rate.
func (b *CostBook) glueFromJobRuns(ctx context.Context, members []string, now time.Time) (map[string]float64, error) {
	out := map[string]float64{ServiceGlue: 0}
	if b.Jobs == nil {
		return out, nil
	}
	since := now.Add(-avgDays * 24 * time.Hour)
	seen := map[string]bool{}
	for _, job := range glueJobs(b.Stage) {
		for _, m := range members {
			runs, err := b.Jobs.ListJobRuns(ctx, job, pipeline.JobMatch{Family: m})
			if err != nil {
				return nil, fmt.Errorf("read the runs of %s: %w", job, err)
			}
			for i := range runs {
				if r := &runs[i]; !r.Start.Before(since) && !seen[job+r.ID] {
					seen[job+r.ID] = true
					out[ServiceGlue] += prices.GlueUSD(r.DPUSeconds, false)
				}
			}
		}
	}
	return out, nil
}

// glueJobs are the stage's Glue jobs the flow templates name.
func glueJobs(stage string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range pipeline.Templates {
		for _, s := range t.Steps {
			for _, bind := range s.Binds {
				if name := "ceap-" + stage + "-" + bind.Name; bind.Kind == pipeline.BindGlue && !seen[name] {
					seen[name] = true
					out = append(out, name)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// quietDay is each scheduled flow's cost per run times its runs a day, plus the storage a day.
func (b *CostBook) quietDay(ctx context.Context, family string, days map[string][]store.CostDay) (float64, error) {
	usd := 0.0
	if b.Runs != nil {
		r, _, err := b.Runs.ReadRuns(ctx, family)
		if err != nil {
			return 0, err
		}
		usd = scheduledPerDay(r)
	}
	s, err := b.storagePerDay(ctx, family, days)
	return usd + s, err
}

func scheduledPerDay(r Runs) float64 {
	usd := 0.0
	for i := range r.Items {
		usd += r.Items[i].PerRunUSD * r.Items[i].PerDay
	}
	return usd
}

// storagePerDay is the newest storage line of the ledger, else the built snapshot's monthly cost over 30.4 days.
func (b *CostBook) storagePerDay(ctx context.Context, family string, days map[string][]store.CostDay) (float64, error) {
	newest := ""
	for day, list := range days {
		for _, d := range list {
			if len(d.Storage) > 0 && day > newest {
				newest = day
			}
		}
	}
	if newest != "" {
		usd := 0.0
		for _, d := range days[newest] {
			for _, s := range d.Storage {
				usd += s.USD
			}
		}
		return usd, nil
	}
	if b.Built == nil {
		return 0, nil
	}
	built, _, err := b.Built.ReadBuilt(ctx, family)
	usd := 0.0
	for _, it := range built.Items {
		usd += it.USDMonth / daysInMonth
	}
	return usd, err
}

// CostSentence is the visible sentence: the quiet day and the 14-day average, both estimates.
func CostSentence(c Cost) string {
	quiet := "Costs about " + usdWords(c.QuietDayUSD)
	if c.QuietDayUSD < underACent {
		quiet = "Costs " + usdWords(c.QuietDayUSD)
	}
	tail := "estimates"
	if c.Source == SourceJobRuns {
		tail += "; " + jobsOnly
	}
	return quiet + " a quiet day and " + usdWords(c.Avg14USD) + " a day over 14 days (" + tail + ")."
}

func usdWords(usd float64) string {
	if usd < underACent {
		return "under 0.01 USD"
	}
	return fmt.Sprintf("%.2f USD", usd)
}

// CostFold splits the cost: the quiet day by scheduled flow and storage, the 14 days by service with how close each
// part is, and what is not counted.
func CostFold(c Cost, r Runs) string {
	var quiet []string
	flows := 0.0
	for i := range r.Items {
		if it := &r.Items[i]; it.PerRunUSD*it.PerDay > 0 {
			usd := it.PerRunUSD * it.PerDay
			flows += usd
			quiet = append(quiet, fmt.Sprintf("%s %s (%.2f USD a run, %s)", strings.ToLower(it.Title), usdWords(usd), it.PerRunUSD, perDayWords(it.PerDay)))
		}
	}
	storage := "storage about " + usdWords(c.QuietDayUSD-flows)
	if c.QuietDayUSD-flows < underACent {
		storage = "storage " + usdWords(c.QuietDayUSD-flows)
	}
	quiet = append(quiet, storage+" ("+AccuracyRough+")")
	return "Quiet day: " + strings.Join(quiet, " and ") + ". " + fourteenDays(c) + " Not counted: " + strings.Join(c.NotCounted, ", ") + "."
}

func perDayWords(perDay float64) string {
	if perDay == 1 {
		return "once a day"
	}
	if perDay*daysInWeek > 0.99 && perDay*daysInWeek < 1.01 {
		return "once a week"
	}
	return fmt.Sprintf("%.2f a day", perDay)
}

func fourteenDays(c Cost) string {
	if c.Source == SourceJobRuns {
		return fmt.Sprintf("14 days of data jobs: %.2f USD (%s).", c.ByService[ServiceGlue], jobRunsWords)
	}
	keys := make([]string, 0, len(c.ByService))
	for k := range c.ByService {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return c.ByService[keys[i]] > c.ByService[keys[j]] })
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s %.2f USD (%s)", serviceName(k), c.ByService[k], c.Accuracy[k]))
	}
	return "14 days: " + strings.Join(parts, ", ") + "."
}
