package main

import (
	"context"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/kb"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/built"
	"github.com/quannh0308/ceap/services/internal/understand/domain"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

// storageLedger adds the built snapshot's storage line of a day to the cost ledger.
type storageLedger struct{ ledger *store.CostLedger }

func (l storageLedger) AddStorage(ctx context.Context, family string, day time.Time, lines map[string]built.StoreCost) error {
	out := make(map[string]store.StorageLine, len(lines))
	for name, c := range lines {
		out[name] = store.StorageLine{Bytes: int64(c.GB * (1 << 30)), USD: c.USD}
	}
	return l.ledger.SetStorage(ctx, family, day, out)
}

// buildWriteup builds CEAP's brief: the composer over the built and runs snapshots and the cost book, the domain
// step, and the knowledge base's embeddings in the ledger. The server gives them its readers.
func buildWriteup(awsCfg aws.Config, cfg config.Config, deps *api.Deps) (*writeup.RunsSnapshots, *writeup.CostBook) {
	db := dynamodb.NewFromConfig(awsCfg)
	ledger, blobs := store.NewCostLedger(db, cfg.TableName), store.NewBlobs(db, cfg.TableName)
	runs := &writeup.RunsSnapshots{DB: db, Table: cfg.TableName, Now: time.Now}
	snap := deps.Writeup.Snapshots
	snap.Ledger = storageLedger{ledger}
	cost := &writeup.CostBook{Ledger: ledger, Runs: runs, Built: snap, Jobs: deps.Flows, Stage: cfg.Stage}
	deps.Writeup.Runs = runs
	deps.Writeup.Writer = &writeup.Writer{Built: snap, Runs: runs, Cost: costCache{Book: cost, Blobs: blobs}, Blobs: blobs, Conv: guardBedrock(awsCfg, "writeup"),
		Model: os.Getenv("CEAP_ASK_WORDS_MODEL_ID"), Now: time.Now,
		Words: writeup.LiveWords{BuiltSentence: built.Sentence, BuiltFold: built.Fold, RunsSentence: writeup.RunsSentence,
			RunsFold: writeup.RunsFold, CostSentence: writeup.CostSentence, CostFold: writeup.CostFold}}
	deps.Writeup.Domain = &domain.Step{Picker: &domain.Picker{}, Checker: &domain.Checker{Sleep: dataset.SleepContext, Wait: domain.DefaultWait},
		Store: &domain.Store{Blobs: blobs, Now: time.Now}}
	deps.Writeup.Compose = true
	if c, ok := deps.FreeAsk.Knowledge.(*kb.Client); ok {
		c.Embeds = ledger
	}
	return runs, cost
}
