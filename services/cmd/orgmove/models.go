package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

type ownerWriter interface {
	GetOwner(ctx context.Context, kind, id string) (org.Owner, bool, error)
	PutOwner(ctx context.Context, o org.Owner) error
}

// readModels finds every model with a version, and the program a response model's version names.
func readModels(ctx context.Context, db tableReader, table string) (map[string]string, error) {
	out := map[string]string{}
	p := dynamodb.NewScanPaginator(db, &dynamodb.ScanInput{TableName: aws.String(table)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", table, err)
		}
		for _, it := range page.Items {
			if name, ok := strings.CutPrefix(readS(it, "pk"), "MODEL#"); ok && strings.HasPrefix(readS(it, "sk"), "VERSION#") {
				out[name] = readS(it, "program")
			}
		}
	}
	return out, nil
}

// modelUnit is the unit of a brain model's family dataset, or of a response model's program.
func modelUnit(ctx context.Context, w ownerWriter, name, programID string) (string, error) {
	kind, id := "program", programID
	if _, family, ok := strings.Cut(name, "@"); ok {
		kind, id = "dataset", family
	}
	if id == "" {
		return org.RootUnit, nil
	}
	return org.UnitOf(ctx, w, kind, id)
}

func backfillOne(ctx context.Context, w io.Writer, rec ownerWriter, name, programID string, dryRun bool) (int, error) {
	if _, found, err := rec.GetOwner(ctx, "model", name); err != nil || found {
		return 0, err
	}
	unit, err := modelUnit(ctx, rec, name, programID)
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(w, "model %s: owner %s\n", name, unit)
	if dryRun {
		return 0, nil
	}
	if err := rec.PutOwner(ctx, org.Owner{Kind: "model", ID: name, Unit: unit, At: time.Now().UTC()}); err != nil && !errors.Is(err, org.ErrExists) {
		return 0, err
	}
	return 1, nil
}

// backfillModels writes the missing owner item of every model with a version; a second run writes nothing.
func backfillModels(ctx context.Context, w io.Writer, db tableReader, rec ownerWriter, table string, dryRun bool) error {
	models, err := readModels(ctx, db, table)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(models))
	for n := range models {
		names = append(names, n)
	}
	sort.Strings(names)
	written := 0
	for _, name := range names {
		n, err := backfillOne(ctx, w, rec, name, models[name], dryRun)
		if err != nil {
			return err
		}
		written += n
	}
	fmt.Fprintf(w, "models with a version: %d, owner items written: %d\n", len(models), written)
	return nil
}
