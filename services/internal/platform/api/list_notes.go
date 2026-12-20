package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	listNoteReaders = 8
	// storyNote marks a note that is a story line while the notes are built, so the family's main row can share it.
	storyNote = "\x00story:"
)

// listNotes says per dataset what CEAP found in it, or the next step: its top story line once told, else why not.
func (s *Server) listNotes(ctx context.Context, datasets []dataset.Dataset, places map[string]home.Placement) []string {
	out := make([]string, len(datasets))
	limit := make(chan struct{}, listNoteReaders)
	var wg sync.WaitGroup
	for i := range datasets {
		wg.Add(1)
		limit <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-limit }()
			out[i] = s.listNote(ctx, &datasets[i], places[datasets[i].ID])
		}(i)
	}
	wg.Wait()
	shareFamilyStory(datasets, places, out)
	return out
}

// shareFamilyStory points a family's main row that has no story line of its own at the member that tells the family's
// story, so each row keeps only facts about its own table.
func shareFamilyStory(datasets []dataset.Dataset, places map[string]home.Placement, notes []string) {
	told := map[string]string{}
	for i := range datasets {
		if main := places[datasets[i].ID].Main; main != "" && main != datasets[i].ID && strings.HasPrefix(notes[i], storyNote) {
			if _, seen := told[main]; !seen {
				told[main] = datasets[i].ID
			}
		}
	}
	for i := range datasets {
		d := &datasets[i]
		if member, ok := told[d.ID]; ok && places[d.ID].Main == d.ID && !strings.HasPrefix(notes[i], storyNote) {
			notes[i] = "What CEAP found is on the " + tableName(member) + " table."
		}
	}
	for i := range notes {
		notes[i] = strings.TrimPrefix(notes[i], storyNote)
	}
}

func (s *Server) listNote(ctx context.Context, d *dataset.Dataset, place home.Placement) string {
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
	if place.Main != "" && place.Main != d.ID {
		return "Read with the rest of " + place.Name + "."
	}
	if s.deps.Home.Blobs != nil {
		if st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, d.ID, d.Version); err == nil && found && st.Status == cube.StatusBuilding {
			return "CEAP is building its summary."
		}
	}
	return "CEAP builds its summary within the hour."
}

// storyLine is the first sentence of the top statement of the version's stored story.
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
	if json.Unmarshal(body, &story) != nil || len(story.Statements) == 0 {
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
