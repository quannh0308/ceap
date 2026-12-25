package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	listNoteReaders = 8
	// storyNote marks a note that is a story line while the notes are built, so the family's main row can share it.
	storyNote = "\x00story:"
	// familyNote marks a family table with no story line of its own, which then gets its own line from its family.
	familyNote = "\x00family"
)

// listNotes says per dataset what CEAP found in it, or the next step: its top story line once told, else why not.
func (s *Server) listNotes(ctx context.Context, datasets []dataset.Dataset, places map[string]home.Placement) []string {
	out := make([]string, len(datasets))
	members := map[string][]*dataset.Dataset{}
	for i := range datasets {
		if main := places[datasets[i].ID].Main; main != "" {
			members[main] = append(members[main], &datasets[i])
		}
	}
	limit := make(chan struct{}, listNoteReaders)
	var wg sync.WaitGroup
	for i := range datasets {
		wg.Add(1)
		limit <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-limit }()
			out[i] = s.listNote(ctx, &datasets[i], places[datasets[i].ID], members[datasets[i].ID])
		}(i)
	}
	wg.Wait()
	s.tableLines(ctx, datasets, places, out)
	return out
}

// tableLines gives each family table that tells no story of its own its own line: what one row is and the table it
// links to, by the column, so no row of the Data list reads as filler about another table.
func (s *Server) tableLines(ctx context.Context, datasets []dataset.Dataset, places map[string]home.Placement, notes []string) {
	families := map[string]*home.Family{}
	for i := range datasets {
		main := places[datasets[i].ID].Main
		if main == "" || !strings.HasPrefix(notes[i], familyNote) {
			continue
		}
		f, ok := families[main]
		if !ok {
			if loaded, _, err := s.loadFamily(ctx, main); err == nil {
				f = &loaded
			}
			families[main] = f
		}
		notes[i] = describeTable(f, datasets[i].ID)
	}
	for i := range notes {
		notes[i] = strings.TrimPrefix(notes[i], storyNote)
	}
}

// describeTable is one family table's own line: "One row is one district; it links to Fin client by district id." A
// family that cannot be read gives the line from the table's own id.
func describeTable(f *home.Family, id string) string {
	noun := business.OwnStem(id)
	if f == nil {
		return "One row is one " + noun + "."
	}
	if n := f.Noun(id); n != "row" {
		noun = n
	}
	line := "One row is one " + noun
	for _, l := range f.Group.Links {
		other := l.To
		if l.To == id {
			other = l.From
		} else if l.From != id {
			continue
		}
		meaning := ""
		if notes := f.Table(id).Notes; notes != nil {
			meaning = notes.Meaning[l.Column]
		}
		return line + "; it links to " + tableName(other) + " by " + plain.ColumnName(l.Column, meaning) + "."
	}
	if other, col, ok := namedLink(f, id); ok {
		return line + "; it links to " + tableName(other) + " by its " + col + "."
	}
	return line + "."
}

// namedLink is the other family table a table points at through a column named for that table's own row, as
// fk_account_account_id or account_id points at an accounts table, for a family whose tables share no key.
func namedLink(f *home.Family, id string) (other, column string, ok bool) {
	cols := f.Table(id).Columns
	for i := range cols {
		name := strings.ReplaceAll(strings.ToLower(cols[i].Name), "_", "")
		for j := range f.Members {
			m := f.Members[j].Dataset
			if stem := business.OwnStem(m); m != id && stem != "" && strings.HasSuffix(name, stem+"id") {
				return m, stem + " id", true
			}
		}
	}
	return "", "", false
}

// noSummary is the note of a table CEAP plans no summary for, so the list never promises one.
const noSummary = "CEAP builds no summary for it: its columns fit no trip, customer, transaction, log or measurement shape."

func (s *Server) listNote(ctx context.Context, d *dataset.Dataset, place home.Placement, members []*dataset.Dataset) string {
	switch {
	case d.Status == dataset.StatusFailed:
		return "The load failed: add the file again."
	case d.Status != dataset.StatusReady:
		return "CEAP is loading it."
	case d.RowCount == 0:
		return "It holds no rows."
	case d.Schema.Status != dataset.SchemaConfirmed:
		return "Waits for a person to confirm what its columns mean."
	}
	if line, ok := s.storyLine(ctx, d.ID, d.Version); ok {
		return storyNote + line
	}
	if place.Main != "" && (place.Main != d.ID || len(members) > 1) {
		return familyNote
	}
	if s.deps.Home.Blobs != nil {
		if st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, d.ID, d.Version); err == nil && found && st.Status == cube.StatusBuilding {
			return "CEAP is building its summary."
		}
	}
	if !s.summaryPlanned(ctx, d, members) {
		return noSummary
	}
	return "CEAP builds its summary within the hour."
}

// summaryPlanned is whether a cube is planned for the table, or for a member of the family it leads. A table whose
// profile cannot be read keeps the promise: the sweep plans it once it can.
func (s *Server) summaryPlanned(ctx context.Context, d *dataset.Dataset, members []*dataset.Dataset) bool {
	if s.deps.DatasetVersions == nil || s.deps.Profiles == nil {
		return true
	}
	for _, m := range append([]*dataset.Dataset{d}, members...) {
		t, err := business.LoadVersion(ctx, s.cubeSources(), m.ID, m.Version)
		if err != nil {
			return true
		}
		if _, ok := cube.BuildPlan(t); ok {
			return true
		}
		if _, ok := cube.LabelPlan(t); ok {
			return true
		}
	}
	return false
}

// storyLine is the first sentence of the top statement of the version's stored story, told under this code's story
// format: a story told under older rules may hold a count those rules got wrong, so the list shows none of it.
func (s *Server) storyLine(ctx context.Context, id string, version int) (string, bool) {
	if s.deps.Home.Blobs == nil {
		return "", false
	}
	pk, sk := storyKey(id, version)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil || !ok {
		return "", false
	}
	var story cube.Story
	if json.Unmarshal(body, &story) != nil || len(story.Statements) == 0 || story.Format != cube.StoryFormat {
		return "", false
	}
	return firstSentence(story.Statements[0].Text), true
}

func firstSentence(text string) string {
	if i := strings.Index(text, ". "); i > 0 {
		return text[:i+1]
	}
	return text
}

// tableName writes a table id as the list shows it: words, first letter in capitals.
func tableName(id string) string {
	words := strings.ReplaceAll(id, "_", " ")
	if words == "" {
		return words
	}
	return strings.ToUpper(words[:1]) + words[1:]
}
