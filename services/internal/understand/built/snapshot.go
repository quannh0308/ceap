package built

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// Stores of the snapshot items, in words.
const (
	StoreTables   = "S3 Tables"
	StorePersonal = "S3 Tables, personal"
	StoreLanding  = "S3"
	StoreVectors  = "S3 Vectors"
)

// TablesWords are the words of the family's own tables in the brief.
const TablesWords = "data tables"

// Count kinds the snapshot itself reads from the table names and the knowledge index.
const (
	CountTables    = "tables"
	CountFinders   = "finders"
	CountModels    = "models"
	CountPersonal  = "personal_tables"
	CountKnowledge = "knowledge"
)

const (
	gib          = float64(1 << 30)
	daysInMonth  = 30.4
	vectorBytes  = 1024 * 4
	vectorMeta   = 2048
	defaultGroup = "group"
)

var landingRoots = []string{"imports", "uploads", "logwork"}

// Dataset is one dataset of a family, with its ready version and its nouns.
type Dataset struct {
	ID      string
	Version int
	Nouns   Nouns
}

// Family is the datasets of one family, main first.
type Family struct {
	ID       string
	Datasets []Dataset
}

// Families reads a family's datasets.
type Families interface {
	Family(ctx context.Context, id string) (Family, error)
}

// Lister lists the table names of one S3 table bucket.
type Lister interface {
	ListTables(ctx context.Context, bucketARN string) ([]string, error)
}

// Size is a table's current files and the bytes only its retained snapshots keep.
type Size struct {
	Files, Bytes, Retained int64
}

// Sizer reads the sizes of tables in the stage's table bucket with one query.
type Sizer interface {
	Sizes(ctx context.Context, tables []string) (map[string]Size, error)
}

// Prefixes sums the bytes under one landing prefix.
type Prefixes interface {
	PrefixBytes(ctx context.Context, prefix string) (int64, error)
}

// Blobs keeps the snapshot.
type Blobs interface {
	GetBlob(ctx context.Context, pk, sk string) ([]byte, bool, error)
	PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error
}

// Counter counts one kind of the family's records in the state table, from the reader that owns them.
type Counter interface {
	Count(ctx context.Context, f Family) (writeup.Count, error)
}

// Engineer lists the jobs, machines and schedules the flows reader binds to a family.
type Engineer interface {
	Resources(ctx context.Context, family string) ([]writeup.BuiltItem, error)
}

// StoreCost is one store's size and its cost a day.
type StoreCost struct {
	GB  float64 `json:"gb"`
	USD float64 `json:"usd"`
}

// Ledger adds the family's storage line of one UTC day to the cost ledger.
type Ledger interface {
	AddStorage(ctx context.Context, family string, day time.Time, storage map[string]StoreCost) error
}

// Snapshots writes and reads the built snapshot of a family. Engineer and Ledger may be nil.
type Snapshots struct {
	Families       Families
	Tables         Lister
	TableBucket    string
	PersonalBucket string
	Sizes          Sizer
	Landing        Prefixes
	LandingBucket  string
	Blobs          Blobs
	Counters       []Counter
	Engineer       Engineer
	Ledger         Ledger
	Now            func() time.Time
}

var (
	_ writeup.SnapshotWriter = (*Snapshots)(nil)
	_ writeup.BuiltReader    = (*Snapshots)(nil)
)

// ReadBuilt reads the family's snapshot; false when none is written yet.
func (s *Snapshots) ReadBuilt(ctx context.Context, family string) (writeup.Built, bool, error) {
	body, found, err := s.Blobs.GetBlob(ctx, writeup.BuiltPrefix+family, writeup.SnapshotSK)
	if err != nil || !found {
		return writeup.Built{}, false, err
	}
	var b writeup.Built
	if err := json.Unmarshal(body, &b); err != nil {
		return writeup.Built{}, false, fmt.Errorf("read the built snapshot of %s: %w", family, err)
	}
	return b, true, nil
}

// Write writes the family's snapshot at most once a UTC day, and its storage line in the cost ledger.
func (s *Snapshots) Write(ctx context.Context, family string) error {
	now := s.Now().UTC()
	old, found, err := s.ReadBuilt(ctx, family)
	if err != nil {
		return err
	}
	if found && old.Format == Format && sameDay(old.ReadAt, now) && !s.tablesChanged(ctx, family, old) {
		return nil
	}
	b, err := s.read(ctx, family, now)
	if err != nil {
		return err
	}
	body, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := s.Blobs.PutBlob(ctx, writeup.BuiltPrefix+family, writeup.SnapshotSK, body, now); err != nil {
		return err
	}
	if s.Ledger == nil {
		return nil
	}
	return s.Ledger.AddStorage(ctx, family, now.Truncate(24*time.Hour), Storage(b))
}

// tablesChanged is whether the family owns another number of tables than the snapshot counted, such as the feature
// and score tables of a model learned after the day's first read; a read that fails counts as no change.
func (s *Snapshots) tablesChanged(ctx context.Context, family string, old writeup.Built) bool {
	f, err := s.Families.Family(ctx, family)
	if err != nil {
		return false
	}
	names, err := s.Tables.ListTables(ctx, s.TableBucket)
	if err != nil {
		return false
	}
	personal, err := s.Tables.ListTables(ctx, s.PersonalBucket)
	if err != nil {
		return false
	}
	own, _ := readOwn(ctx, f, names, DatasetIDs(slices.Concat(names, personal)))
	for _, c := range old.Counts {
		if c.Kind == CountTables {
			return c.N != int64(len(own))
		}
	}
	return false
}

func sameDay(a, b time.Time) bool {
	return a.UTC().Format(time.DateOnly) == b.UTC().Format(time.DateOnly)
}

// Format is the words version of the snapshot: 2 counts a model with no score table as one not in use yet; 3 leaves
// test work out and names the tables in plain words.
const Format = 3

func (s *Snapshots) read(ctx context.Context, family string, now time.Time) (writeup.Built, error) {
	f, err := s.Families.Family(ctx, family)
	if err != nil {
		return writeup.Built{}, err
	}
	names, err := s.Tables.ListTables(ctx, s.TableBucket)
	if err != nil {
		return writeup.Built{}, err
	}
	personal, err := s.Tables.ListTables(ctx, s.PersonalBucket)
	if err != nil {
		return writeup.Built{}, err
	}
	ids := DatasetIDs(slices.Concat(names, personal))
	own, stage := readOwn(ctx, f, names, ids)
	mine, _ := readOwn(ctx, f, personal, ids)
	b := writeup.Built{Family: family, ReadAt: now, Stage: stageItems(stage), Format: Format}
	if err := s.addTables(ctx, &b, own, now); err != nil {
		return writeup.Built{}, err
	}
	if len(mine) > 0 {
		b.Items = append(b.Items, personalItem(s.PersonalBucket, mine))
	}
	if err := s.addLanding(ctx, &b, f, now); err != nil {
		return writeup.Built{}, err
	}
	b.Counts = append(tableCounts(own), writeup.Count{Kind: CountPersonal, Words: "personal tables", N: int64(len(mine))})
	if err := s.addCounts(ctx, &b, f, now); err != nil {
		return writeup.Built{}, err
	}
	err = s.addEngineer(ctx, &b)
	return b, err
}

// readOwn reads the names, keeps the family's tables and the stage's, and skips a name it cannot read.
func readOwn(ctx context.Context, f Family, names, ids []string) (own, stage []Table) {
	nouns := nounsOf(f)
	for _, n := range names {
		if testTable(n) {
			continue
		}
		t, err := Read(n, ids, nouns)
		if err != nil {
			slog.WarnContext(ctx, "a table has no purpose in words", "table", n, "error", err)
			continue
		}
		if t.Kind == KindStage {
			stage = append(stage, t)
		} else if slices.ContainsFunc(f.Datasets, func(d Dataset) bool { return d.ID == t.Dataset }) {
			own = append(own, t)
		}
	}
	return own, stage
}

func nounsOf(f Family) func(string) Nouns {
	return func(id string) Nouns {
		n := Nouns{Row: "row", Entity: defaultGroup}
		for _, d := range f.Datasets {
			if d.ID == id {
				n.Row, n.Entity = cmpOr(d.Nouns.Row, n.Row), cmpOr(d.Nouns.Entity, n.Entity)
			}
		}
		return n
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (s *Snapshots) addTables(ctx context.Context, b *writeup.Built, own []Table, now time.Time) error {
	names := make([]string, 0, len(own))
	for _, t := range own {
		names = append(names, t.Name)
	}
	sizes, err := s.Sizes.Sizes(ctx, names)
	if err != nil {
		return err
	}
	at := now.Format(time.DateOnly)
	for _, t := range own {
		z := sizes[t.Name]
		b.Items = append(b.Items, writeup.BuiltItem{Purpose: t.Purpose, Store: StoreTables, Bytes: z.Bytes, Retained: z.Retained,
			SizeAt: at, Engineer: t.Name, USDMonth: monthUSD(z.Bytes+z.Retained, prices.S3TablesGBMonth)})
	}
	return nil
}

func personalItem(bucket string, mine []Table) writeup.BuiltItem {
	names := make([]string, 0, len(mine))
	for _, t := range mine {
		names = append(names, t.Name)
	}
	words := counted(writeup.Count{N: int64(len(mine)), Words: "personal tables"})
	return writeup.BuiltItem{Purpose: words + ", read only by the load step; size not read",
		Store: StorePersonal, Engineer: bucket + ": " + strings.Join(names, ", ")}
}

func (s *Snapshots) addLanding(ctx context.Context, b *writeup.Built, f Family, now time.Time) error {
	for _, d := range f.Datasets {
		for _, root := range landingRoots {
			prefix := root + "/" + d.ID + "/"
			n, err := s.Landing.PrefixBytes(ctx, prefix)
			if err != nil {
				return err
			}
			if n > 0 {
				b.Items = append(b.Items, writeup.BuiltItem{Purpose: "landing files", Store: StoreLanding, Bytes: n,
					SizeAt: now.Format(time.DateOnly), Engineer: "s3://" + s.LandingBucket + "/" + prefix,
					USDMonth: monthUSD(n, prices.S3StandardGBMonth)})
			}
		}
	}
	return nil
}

func (s *Snapshots) addCounts(ctx context.Context, b *writeup.Built, f Family, now time.Time) error {
	for _, c := range s.Counters {
		n, err := c.Count(ctx, f)
		if err != nil {
			return err
		}
		b.Counts = append(b.Counts, n)
		if n.Kind == CountKnowledge && n.N > 0 {
			bytes := n.N * (vectorBytes + vectorMeta)
			b.Items = append(b.Items, writeup.BuiltItem{Purpose: "knowledge entries for Ask CEAP", Store: StoreVectors,
				Bytes: bytes, SizeAt: now.Format(time.DateOnly), Engineer: "knowledge index of " + f.ID,
				USDMonth: monthUSD(bytes, prices.S3VectorsGBMonth)})
		}
	}
	return nil
}

func (s *Snapshots) addEngineer(ctx context.Context, b *writeup.Built) error {
	if s.Engineer == nil {
		return nil
	}
	items, err := s.Engineer.Resources(ctx, b.Family)
	for _, it := range items {
		if !writeup.TestWork("", it.Purpose) {
			b.Items = append(b.Items, it)
		}
	}
	return err
}

func stageItems(stage []Table) []writeup.BuiltItem {
	out := make([]writeup.BuiltItem, 0, len(stage))
	for _, t := range stage {
		out = append(out, writeup.BuiltItem{Purpose: t.Purpose, Store: StoreTables, Engineer: t.Name})
	}
	return out
}

// tableCounts counts the family's tables, its model finders and its models by name. A model with features and no
// score table has scored nothing, so it reads as one not in use yet, as the Models page says.
func tableCounts(own []Table) []writeup.Count {
	finders, models, scored := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, t := range own {
		switch t.Kind {
		case KindFinder:
			finders[t.Purpose] = true
		case KindFeature:
			models[t.Model] = true
		case KindScore:
			models[t.Model], scored[t.Model] = true, true
		}
	}
	out := []writeup.Count{
		{Kind: CountTables, Words: TablesWords, N: int64(len(own))},
		{Kind: CountFinders, Words: "model finders", N: int64(len(finders))},
	}
	for _, m := range slices.Sorted(maps.Keys(models)) {
		words := m + " model"
		if !scored[m] {
			words += " not in use yet"
		}
		out = append(out, writeup.Count{Kind: CountModels, Words: words, N: 1})
	}
	return out
}

func monthUSD(bytes int64, rate float64) float64 {
	return float64(bytes) / gib * rate
}

// Storage is the snapshot's storage line of the cost ledger: each store's size and cost a day.
func Storage(b writeup.Built) map[string]StoreCost {
	keys := map[string]string{StoreTables: "s3tables", StorePersonal: "personal", StoreLanding: "landing", StoreVectors: "vectors"}
	out := map[string]StoreCost{}
	for _, it := range b.Items {
		k, ok := keys[it.Store]
		if !ok {
			continue
		}
		c := out[k]
		c.GB += float64(it.Bytes+it.Retained) / gib
		c.USD += it.USDMonth / daysInMonth
		out[k] = c
	}
	return out
}
