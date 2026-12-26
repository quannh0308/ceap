package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go/middleware"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/touch"
)

// Lake is what the score flow blocks read and write: Athena queries on the lake, and the row snapshots of a run
// under executions/ in the artifacts bucket.
type Lake interface {
	Query(ctx context.Context, sqlText string) ([][]string, error)
	QueryPersonal(ctx context.Context, sqlText string) ([][]string, error)
	PutJSON(ctx context.Context, key string, v any) error
	GetJSON(ctx context.Context, key string, v any) error
}

type awsLake struct {
	athena    athenarun.Runner
	workgroup string
	catalog   string
	personal  string
	objects   *s3.Client
	bucket    string
}

func (l *awsLake) Query(ctx context.Context, sqlText string) ([][]string, error) {
	return l.run(ctx, l.catalog, sqlText)
}

// QueryPersonal reads a table of the personal bucket, where a person family's entity rows live.
func (l *awsLake) QueryPersonal(ctx context.Context, sqlText string) ([][]string, error) {
	return l.run(ctx, l.personal, sqlText)
}

func (l *awsLake) run(ctx context.Context, catalog, sqlText string) ([][]string, error) {
	res, err := l.athena.Run(ctx, athenarun.Query{SQL: sqlText, Workgroup: l.workgroup, Catalog: catalog, Database: "ceap"})
	if err != nil {
		return nil, queryError(err)
	}
	return athenarun.Strings(res.Rows), nil
}

// queryError keeps a query Athena ran and refused as permanent; a failed call or a timeout is tried again.
func queryError(err error) error {
	if strings.Contains(err.Error(), " FAILED: ") {
		return runner.Stopped("the Athena query failed", err)
	}
	return transient(err)
}

func (l *awsLake) PutJSON(ctx context.Context, key string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = l.objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(l.bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String("application/json")})
	return transient(err)
}

func (l *awsLake) GetJSON(ctx context.Context, key string, v any) error {
	out, err := l.objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(l.bucket), Key: aws.String(key)})
	if err != nil {
		return runner.Stopped("a file the step reads cannot be read", fmt.Errorf("read %s: %w", key, err))
	}
	defer out.Body.Close()
	body, err := io.ReadAll(out.Body)
	if err != nil {
		return transient(err)
	}
	return json.Unmarshal(body, v)
}

// World holds the clients of one Lambda; tests set it to fakes.
type World struct {
	Lake      Lake
	Send      *SendDeps
	Now       func() time.Time
	Personal  string
	TableCat  string
	Stage     string
	setupOnce sync.Once
	setupErr  error
}

var world = &World{Now: time.Now}

func (w *World) ready(ctx context.Context) error {
	w.setupOnce.Do(func() {
		if w.Lake != nil {
			return
		}
		cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithAPIOptions([]func(*middleware.Stack) error{touch.Middleware}))
		if err != nil {
			w.setupErr = err
			return
		}
		w.Stage, w.TableCat, w.Personal = os.Getenv("CEAP_STAGE"), os.Getenv("CEAP_TABLE_CATALOG"), os.Getenv("CEAP_PERSONAL_CATALOG")
		w.Lake = &awsLake{athena: athenarun.Runner{Client: athena.NewFromConfig(cfg), Sleep: sleep, Poll: time.Second, Polls: 240},
			workgroup: os.Getenv("CEAP_ATHENA_WORKGROUP"), catalog: w.TableCat, personal: w.Personal, objects: s3.NewFromConfig(cfg), bucket: os.Getenv("CEAP_ARTIFACTS_BUCKET")}
		db := dynamodb.NewFromConfig(cfg)
		w.Send = newSendDeps(db, awslambda.NewFromConfig(cfg), glue.NewFromConfig(cfg), os.Getenv("CEAP_TABLE_NAME"), os.Getenv("CEAP_EXECUTOR_FUNCTION"), os.Getenv("CEAP_LISTS_JOB"))
	})
	return w.setupErr
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func transient(err error) error {
	if err == nil {
		return nil
	}
	var p *runner.BlockPermanent
	if errors.As(err, &p) {
		return err
	}
	return &runner.BlockTransient{Words: err.Error()}
}

// Unit is one unit of a recipe as it moves through the score flow: what the target list names, with every score
// column passed through.
type Unit struct {
	Key        string             `json:"unitKey"`
	Score      float64            `json:"score"`
	Values     map[string]float64 `json:"values,omitempty"`
	Low        float64            `json:"low,omitempty"`
	High       float64            `json:"high,omitempty"`
	Rows       int                `json:"rows"`
	Zone       string             `json:"zone,omitempty"`
	Day        string             `json:"day,omitempty"`
	Hour       int                `json:"hour,omitempty"`
	At         string             `json:"at,omitempty"`
	Origin     string             `json:"origin,omitempty"`
	Band       string             `json:"band,omitempty"`
	Method     string             `json:"method,omitempty"`
	Peak       bool               `json:"peak,omitempty"`
	Segment    string             `json:"segment,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Rank       int                `json:"rank,omitempty"`
	Arm        string             `json:"arm,omitempty"`
	SendStatus string             `json:"sendStatus,omitempty"`
	SentAt     string             `json:"sentAt,omitempty"`
	DropReason string             `json:"dropReason,omitempty"`
	ActionID   string             `json:"actionId,omitempty"`
	Message    string             `json:"message,omitempty"`
	Features   map[string]float64 `json:"features,omitempty"`
}

// Snapshot is the rows file of one block output.
type Snapshot struct {
	Units []Unit `json:"units"`
}

func snapshotKey(runID, block, name string) string {
	return fmt.Sprintf("executions/%s/%s/%s.json", runID, block, name)
}

func tableRef(table, key string) map[string]any {
	return map[string]any{"table": table, "snapshot": key}
}

func readUnits(ctx context.Context, data map[string]any, field string) ([]Unit, error) {
	ref, _ := data[field].(map[string]any)
	key, _ := ref["snapshot"].(string)
	if key == "" {
		return nil, permanent("the input has no %s snapshot to read", field)
	}
	var s Snapshot
	if err := world.Lake.GetJSON(ctx, key, &s); err != nil {
		return nil, err
	}
	return s.Units, nil
}

func writeUnits(ctx context.Context, b *runner.BlockInput, name string, units []Unit) (string, error) {
	key := snapshotKey(b.Flow.RunID, b.Block, name)
	return key, world.Lake.PutJSON(ctx, key, Snapshot{Units: units})
}

func mainData(b *runner.BlockInput) (map[string]any, error) {
	if b.Main == nil || b.Main.Data == nil {
		return nil, permanent("the %s block has no main input", b.Block)
	}
	return b.Main.Data, nil
}

func sqlString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func lakeTable(family, kind, recipeID string) string {
	return fmt.Sprintf("ds_%s__%s_%s", family, kind, strings.ReplaceAll(recipeID, "-", "_"))
}

// asOf is the day the run reads up to: the past origin of a practice run, else the run day.
func asOf(in mr.FlowInput) string {
	if in.Origin != "" {
		return in.Origin[:min(len(in.Origin), 10)]
	}
	return in.RunDay
}

func ensureReady(ctx context.Context) error {
	if err := world.ready(ctx); err != nil {
		return transient(err)
	}
	return nil
}
