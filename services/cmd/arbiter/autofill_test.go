package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeFiles struct {
	written map[string][]chooser.Proposal
	err     error
}

func (f *fakeFiles) WriteProposalFile(_ context.Context, _, kind string, props []chooser.Proposal) error {
	if f.written == nil {
		f.written = map[string][]chooser.Proposal{}
	}
	f.written[kind] = props
	return f.err
}

type rowsQuerier struct{ lookup [][]string }

func (q rowsQuerier) QueryRows(_ context.Context, sql string, _ []string) ([][]string, error) {
	if !strings.Contains(sql, "xxhash64") {
		return q.lookup, nil
	}
	var rows [][]string
	for i := range 60 {
		s := "m" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		rows = append(rows, []string{"hidden", s, "box", "", "1"}, []string{"count", s, "box", "BOX", "20"})
	}
	return rows, nil
}

type columnProfiles struct{}

func (columnProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	return []dataset.ColumnProfile{{Name: "stock_code"}, {Name: "description"}}, nil
}

func newFakeAutofill(lookup [][]string) func() autofillEstimator {
	return func() autofillEstimator {
		return autofill.NewEstimator(rowsQuerier{lookup: lookup}, columnProfiles{}, "cat")
	}
}

var twoSubjects = [][]string{{"0", "zinc lace box", "ZINC LACE BOX", "12"}, {"1", "mug", "MUG", "2"}}

func TestChooseDryRunWritesNoFillAndLowFillsFallThroughToAsk(t *testing.T) {
	deps, _, writer, _ := buildDeps(t, 3)
	deps.newAutofill = newFakeAutofill(twoSubjects)
	files := deps.files.(*fakeFiles)
	out, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "dry_run"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Proposed["auto_fill"] != 1 || out.Proposed["ask"] != 2 {
		t.Fatalf("proposed = %v", out.Proposed)
	}
	if files.written != nil {
		t.Fatalf("a dry run wrote proposal files: %v", files.written)
	}
	if len(writer.props) != 3 || writer.props[0].Value != "ZINC LACE BOX" || writer.props[1].Kind != "ask" {
		t.Fatalf("proposals = %+v", writer.props)
	}
}

func TestChooseStoresTheAutofillSection(t *testing.T) {
	deps, db, _, _ := buildDeps(t, 3)
	deps.newAutofill = newFakeAutofill(twoSubjects)
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "dry_run"}); err != nil {
		t.Fatal(err)
	}
	preview, ok := db.updates[0].ExpressionAttributeValues[":p"]
	if !ok {
		t.Fatal("no preview stored")
	}
	var stored chooser.Preview
	if err := decodePreview(preview, &stored); err != nil {
		t.Fatal(err)
	}
	af := stored.Autofill
	if af == nil || af.Fills["description"] != 1 || af.FellThrough != 2 || af.MinConfidence != 0.9 || len(af.Masked) != 1 {
		t.Fatalf("autofill = %+v", af)
	}
}

func TestChooseLiveRunWritesTheFillFileAndSkipsTheRest(t *testing.T) {
	deps, db, writer, _ := buildDeps(t, 3)
	deps.newAutofill = newFakeAutofill(twoSubjects)
	db.run["mode"] = stringValue(store.ModeLive)
	files := deps.files.(*fakeFiles)
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err != nil {
		t.Fatal(err)
	}
	fills := files.written["auto_fill"]
	if len(fills) != 1 || fills[0].Subject != "0" || fills[0].Source != "lookup_same_key:12 rows" {
		t.Fatalf("fill file = %+v", fills)
	}
	if asks := files.written["ask"]; len(asks) != 2 || len(writer.props) != 0 {
		t.Fatalf("ask file = %+v, skipped proposals = %+v", asks, writer.props)
	}
	files.err = chooser.ErrWriteFailed
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); !errors.Is(err, chooser.ErrWriteFailed) {
		t.Fatalf("err = %v", err)
	}
}

func TestChooseFailsOnAnUnknownField(t *testing.T) {
	deps, _, _, _ := buildDeps(t, 1)
	deps.gaps.(*fakeGaps).eligible[0].Field = "colour"
	_, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "dry_run"})
	if !errors.Is(err, autofill.ErrUnknownField) || strings.Index(err.Error(), "unknown_field") > strings.Index(err.Error(), "estimate_failed") {
		t.Fatalf("err = %v, want unknown_field first", err)
	}
}

func decodePreview(av types.AttributeValue, out *chooser.Preview) error {
	return attributevalue.Unmarshal(av, out)
}

func stringValue(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
