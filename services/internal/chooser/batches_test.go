package chooser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

func TestSplitBatches(t *testing.T) {
	cases := []struct {
		name        string
		total, size int
		want        [][2]int
	}{
		{"none", 0, 500, nil},
		{"one partial", 3, 500, [][2]int{{0, 3}}},
		{"exact", 1000, 500, [][2]int{{0, 500}, {500, 1000}}},
		{"remainder", 1001, 500, [][2]int{{0, 500}, {500, 1000}, {1000, 1001}}},
		{"default size", 501, 0, [][2]int{{0, 500}, {500, 501}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if diff := cmp.Diff(c.want, SplitBatches(c.total, c.size)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func readBatchedIDs(t *rapid.T, files *ProposalFiles, batches []Batch, size int) map[string]int {
	seen := map[string]int{}
	for _, b := range batches {
		got, err := files.ReadIDBatch(context.Background(), b.Key)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != b.Size || b.Size > size {
			t.Fatalf("batch %s holds %d, says %d", b.Key, len(got), b.Size)
		}
		for _, id := range got {
			seen[id]++
		}
	}
	return seen
}

func TestBatchesCoverEveryActionOnce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		total := rapid.IntRange(0, 5000).Draw(t, "total")
		size := rapid.IntRange(1, 700).Draw(t, "size")
		ids := make([]string, total)
		for i := range ids {
			ids[i] = fmt.Sprintf("a%d", i)
		}
		files := NewProposalFiles(&fakeObjects{objects: map[string][]byte{}}, "b")
		batches, err := files.WriteIDBatches(context.Background(), "r1", "ask", ids, size)
		if err != nil {
			t.Fatal(err)
		}
		seen := readBatchedIDs(t, files, batches, size)
		sum := 0
		for _, n := range seen {
			sum += n
		}
		if sum != total || len(seen) != total {
			t.Fatalf("batches hold %d actions (%d distinct), want %d", sum, len(seen), total)
		}
	})
}

func TestProposalBatchesAndManifestRoundTrip(t *testing.T) {
	fake := &fakeObjects{objects: map[string][]byte{}}
	files := NewProposalFiles(fake, "b")
	props := []Proposal{{GapID: "g1", Kind: "auto_fill", Value: "BOX"}, {GapID: "g2", Kind: "auto_fill", Value: "MUG"}}
	batches, err := files.WriteProposalBatches(context.Background(), "r1", "auto_fill", props, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []Batch{{"auto_fill", "runs/r1/batches/auto_fill-000000.jsonl", 1}, {"auto_fill", "runs/r1/batches/auto_fill-000001.jsonl", 1}}
	if diff := cmp.Diff(want, batches); diff != "" {
		t.Fatal(diff)
	}
	got, err := files.ReadProposalBatch(context.Background(), batches[1].Key)
	if err != nil || len(got) != 1 || got[0].GapID != "g2" {
		t.Fatalf("batch = %+v, %v", got, err)
	}
	if err := files.WriteManifest(context.Background(), "r1", nil); err != nil {
		t.Fatal(err)
	}
	var manifest []Batch
	if err := json.Unmarshal(fake.objects["b/runs/r1/batches/manifest.json"], &manifest); err != nil || manifest == nil || len(manifest) != 0 {
		t.Fatalf("empty manifest = %q", fake.objects["b/runs/r1/batches/manifest.json"])
	}
}

func TestBatchErrors(t *testing.T) {
	fake := &fakeObjects{objects: map[string][]byte{"b/bad.jsonl": []byte("{\"x\":1}\n")}}
	files := NewProposalFiles(fake, "b")
	if _, err := files.ReadIDBatch(context.Background(), "bad.jsonl"); !errors.Is(err, ErrBadBatch) {
		t.Fatalf("bad line: %v", err)
	}
	if _, err := files.ReadIDBatch(context.Background(), "missing.jsonl"); err == nil {
		t.Fatal("missing batch read")
	}
	if _, err := files.ReadProposalBatch(context.Background(), "missing.jsonl"); err == nil {
		t.Fatal("missing proposal batch read")
	}
	fake.putErr = errors.New("boom")
	if _, err := files.WriteIDBatches(context.Background(), "r1", "ask", []string{"a"}, 1); !errors.Is(err, ErrWriteFailed) {
		t.Fatalf("put error: %v", err)
	}
	if err := files.WriteManifest(context.Background(), "r1", nil); !errors.Is(err, ErrWriteFailed) {
		t.Fatalf("manifest put error: %v", err)
	}
}
