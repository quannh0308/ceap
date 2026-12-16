package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

type scanner interface {
	Scan(ctx context.Context, in *dynamodb.ScanInput, opts ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error)
}

// copyLegacy reads every item of the state table once and writes the audit entries of the older histories; a second copy writes nothing new.
func copyLegacy(ctx context.Context, db scanner, table string, t audit.Trail) (copied, skipped int, err error) {
	p := dynamodb.NewScanPaginator(db, &dynamodb.ScanInput{TableName: aws.String(table)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return copied, skipped, fmt.Errorf("scan %s: %w", table, err)
		}
		for _, it := range page.Items {
			entries := legacyEntries(it)
			for i := range entries {
				_, err := t.Record(ctx, entries[i])
				switch {
				case errors.Is(err, audit.ErrExists):
					skipped++
				case err != nil:
					return copied, skipped, err
				default:
					copied++
				}
			}
		}
	}
	return copied, skipped, nil
}

func main() {
	stage := flag.String("stage", "", "the stage whose state table to copy, for example dev")
	index := flag.Bool("index", false, "write the unit index item of each entry that has none, and change no entry")
	flag.Parse()
	if *stage == "" {
		log.Fatal("auditcopy: --stage is required")
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("auditcopy: %v", err)
	}
	db, table := dynamodb.NewFromConfig(cfg), "ceap-"+*stage+"-state"
	if *index {
		written, skipped, err := store.NewAudit(db, table, *stage).BackfillIndex(ctx)
		if err != nil {
			log.Fatalf("auditcopy: %v", err)
		}
		fmt.Fprintf(os.Stdout, "wrote %d index items, %d entries already had one\n", written, skipped)
		return
	}
	copied, skipped, err := copyLegacy(ctx, db, table, store.NewAudit(db, table, *stage).Trail(time.Now))
	if err != nil {
		log.Fatalf("auditcopy: %v", err)
	}
	fmt.Fprintf(os.Stdout, "copied %d entries, %d were already copied\n", copied, skipped)
}
