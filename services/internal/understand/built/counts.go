package built

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// Count kinds of the state records.
const (
	CountModelRuns  = "model_runs"
	CountChecks     = "checks"
	CountModelPages = "model_pages"
	CountPrograms   = "programs"
	CountAnswers    = "answers"
)

// Keys of the state records, as their owners write them: the finder jobs (MODELRUN#), the model page reader
// (MODELPAGE#), Ask CEAP (ASK#) and the knowledge refresh (KB# / INDEX).
const (
	modelPagePrefix = "MODELPAGE#"
	askPrefix       = "ASK#"
	kbPrefix        = "KB#"
	kbIndexSK       = "INDEX"
)

// QueryAPI is the DynamoDB call a key counter makes.
type QueryAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

// KeyCounter counts the records under the partition keys one owner writes, with a COUNT query per key and no scan.
type KeyCounter struct {
	DB      QueryAPI
	Table   string
	Kind    string
	Words   string
	History bool
	Keys    func(f Family) []string
}

// Count adds the records of every key.
func (k KeyCounter) Count(ctx context.Context, f Family) (writeup.Count, error) {
	c := writeup.Count{Kind: k.Kind, Words: k.Words, History: k.History}
	for _, pk := range k.Keys(f) {
		in := &dynamodb.QueryInput{TableName: aws.String(k.Table), Select: types.SelectCount,
			KeyConditionExpression:    aws.String("pk = :pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: pk}}}
		for {
			page, err := k.DB.Query(ctx, in)
			if err != nil {
				return writeup.Count{}, fmt.Errorf("count the %s of %s: %w", k.Words, pk, err)
			}
			c.N += int64(page.Count)
			if len(page.LastEvaluatedKey) == 0 {
				break
			}
			in.ExclusiveStartKey = page.LastEvaluatedKey
		}
	}
	return c, nil
}

// StateCounters are the built counts and the history count of the state table, each from its owner's keys.
func StateCounters(db QueryAPI, table string) []Counter {
	perDataset := func(prefix string) func(Family) []string {
		return func(f Family) []string {
			out := make([]string, 0, len(f.Datasets))
			for _, d := range f.Datasets {
				out = append(out, prefix+d.ID)
			}
			return out
		}
	}
	return []Counter{
		KeyCounter{DB: db, Table: table, Kind: CountModelRuns, Words: "model runs", Keys: perDataset(store.ModelRunPrefix)},
		KeyCounter{DB: db, Table: table, Kind: CountChecks, Words: "checks", Keys: checkKeys},
		KeyCounter{DB: db, Table: table, Kind: CountModelPages, Words: "model pages", Keys: perDataset(modelPagePrefix)},
		KeyCounter{DB: db, Table: table, Kind: CountAnswers, Words: "answers you asked for", History: true,
			Keys: func(f Family) []string { return []string{askPrefix + f.ID} }},
	}
}

// checkKeys are the finding keys of every version of every dataset up to its ready one.
func checkKeys(f Family) []string {
	var out []string
	for _, d := range f.Datasets {
		for v := 1; v <= d.Version; v++ {
			out = append(out, store.FindingKey(d.ID, v))
		}
	}
	return out
}

// KnowledgeCounter counts the family's knowledge entries from its knowledge index.
type KnowledgeCounter struct {
	Blobs Blobs
}

// Count reads the index; a family with no index has no entries.
func (k KnowledgeCounter) Count(ctx context.Context, f Family) (writeup.Count, error) {
	c := writeup.Count{Kind: CountKnowledge, Words: "knowledge entries"}
	body, found, err := k.Blobs.GetBlob(ctx, kbPrefix+f.ID, kbIndexSK)
	if err != nil || !found {
		return c, err
	}
	var idx struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(body, &idx); err != nil {
		return c, fmt.Errorf("read the knowledge index of %s: %w", f.ID, err)
	}
	c.N = int64(len(idx.IDs))
	return c, nil
}

// ProgramLister lists the latest version of each program.
type ProgramLister interface {
	ListPrograms(ctx context.Context, reach access.Reach) ([]program.Version, error)
}

// ProgramCounter counts the programs on the family's datasets.
type ProgramCounter struct {
	Programs ProgramLister
}

// Count counts the programs whose dataset is one of the family's.
func (p ProgramCounter) Count(ctx context.Context, f Family) (writeup.Count, error) {
	c := writeup.Count{Kind: CountPrograms, Words: "programs"}
	all, err := p.Programs.ListPrograms(ctx, access.ReachOf(ctx))
	if err != nil {
		return c, err
	}
	for i := range all {
		if writeup.TestWork(all[i].ID, "") {
			continue
		}
		if slices.ContainsFunc(f.Datasets, func(d Dataset) bool { return d.ID == all[i].DatasetID }) {
			c.N++
		}
	}
	return c, nil
}
