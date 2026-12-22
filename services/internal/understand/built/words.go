package built

import (
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

const (
	staleAfter = 48 * time.Hour
	gb         = 1e9
	mb         = 1e6
	kb         = 1e3
	foldGB     = 100 * mb
)

var snapshotKinds = map[string]bool{CountTables: true, CountFinders: true, CountModels: true, CountPersonal: true, CountKnowledge: true}

// Sentence is the Built sentence of the brief: "Built 11 data tables (37.6 GB), 4 model finders, 1 tip model
// and 87 knowledge entries." A snapshot older than 2 days says which day its size is from.
func Sentence(b writeup.Built, now time.Time) string {
	size := TotalSize(currentBytes(b))
	if now.Sub(b.ReadAt) > staleAfter {
		size += ", size from " + b.ReadAt.UTC().Format("2 Jan")
	}
	var parts []string
	for _, c := range b.Counts {
		switch {
		case c.Kind == CountFinders && c.N > 0, c.Kind == CountModels, c.Kind == CountKnowledge && c.N > 0:
			parts = append(parts, counted(c))
		}
	}
	tables := countOf(b, CountTables)
	tables.Words = TablesWords
	head := fmt.Sprintf("Built %s (%s)", counted(tables), size)
	return joinAnd(append([]string{head}, parts...)) + "."
}

// storeWords say where CEAP keeps an item, in the owner's words; a store not named here is a flow's step, which the
// owner's fold leaves to Runs.
var storeWords = map[string]string{StoreTables: "", StorePersonal: "kept apart", StoreLanding: "files", StoreVectors: "search index"}

// Fold lists each item with its purpose and size, the retained snapshots and the state records; the engineer view
// adds the AWS names and the flows' steps.
func Fold(b writeup.Built, engineer bool) []string {
	var out []string
	var retained int64
	for _, it := range b.Items {
		where, data := storeWords[it.Store]
		if !engineer && !data {
			continue
		}
		line := it.Purpose
		if it.Bytes > 0 {
			line += " " + FoldSize(it.Bytes)
		}
		switch {
		case engineer && it.Store != StoreTables:
			line += " (" + it.Store + ")"
		case !engineer && where != "":
			line += " (" + where + ")"
		}
		if engineer && it.Engineer != "" {
			line += ", " + it.Engineer
		}
		out = append(out, line)
		retained += it.Retained
	}
	if retained > 0 {
		out = append(out, "plus about "+FoldSize(retained)+" of retained snapshots until they expire (rough)")
	}
	if s := stateLine(b.Counts); s != "" {
		out = append(out, s)
	}
	return out
}

// stateLine names the built records of the state table, and the history apart.
func stateLine(counts []writeup.Count) string {
	var built, history []string
	for _, c := range counts {
		switch {
		case snapshotKinds[c.Kind] || c.N == 0:
		case c.History:
			history = append(history, counted(c))
		default:
			built = append(built, counted(c))
		}
	}
	if len(built) == 0 && len(history) == 0 {
		return ""
	}
	line := "In CEAP's records: " + joinAnd(built)
	if len(history) > 0 {
		line += "; and keeps " + joinAnd(history) + " (history)"
	}
	return strings.Replace(line, ": ; and", ":", 1) + "."
}

func currentBytes(b writeup.Built) int64 {
	var n int64
	for _, it := range b.Items {
		if it.Store == StoreTables {
			n += it.Bytes
		}
	}
	return n
}

func countOf(b writeup.Built, kind string) writeup.Count {
	for _, c := range b.Counts {
		if c.Kind == kind {
			return c
		}
	}
	return writeup.Count{Kind: kind, Words: TablesWords}
}

func counted(c writeup.Count) string {
	w := c.Words
	if c.N == 1 {
		w = singular(w)
	}
	return fmt.Sprintf("%d %s", c.N, w)
}

// singular makes the first plural word of the words singular: model runs, answers you asked for, knowledge entries.
func singular(words string) string {
	ws := strings.Fields(words)
	for i, w := range ws {
		switch {
		case strings.HasSuffix(w, "ies"):
			ws[i] = strings.TrimSuffix(w, "ies") + "y"
		case strings.HasSuffix(w, "s"):
			ws[i] = strings.TrimSuffix(w, "s")
		default:
			continue
		}
		break
	}
	return strings.Join(ws, " ")
}

func joinAnd(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// TotalSize is a size in the sentence: 37.6 GB, 13 MB, 120 KB.
func TotalSize(bytes int64) string {
	switch b := float64(bytes); {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", b/gb)
	case b >= mb:
		return fmt.Sprintf("%.0f MB", b/mb)
	default:
		return fmt.Sprintf("%.0f KB", b/kb)
	}
}

// FoldSize is a size in the fold: 24.77 GB, 0.19 GB, 7 MB, 112 KB.
func FoldSize(bytes int64) string {
	if float64(bytes) >= foldGB {
		return fmt.Sprintf("%.2f GB", float64(bytes)/gb)
	}
	return TotalSize(bytes)
}
