package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type event struct {
	Op       string          `json:"op"`
	Source   source.Source   `json:"source"`
	Dataset  string          `json:"dataset"`
	Version  int             `json:"version"`
	Items    []source.Item   `json:"items"`
	Complete source.Complete `json:"complete"`
	SHA256   string          `json:"sha256"`
	Prefix   string          `json:"prefix"`
	Format   string          `json:"format"`
}

type result struct {
	Check   *source.Check   `json:"check,omitempty"`
	Listing *source.Listing `json:"listing,omitempty"`
	Aborted int             `json:"aborted"`
	Sizing  *source.Sizing  `json:"sizing,omitempty"`
}

var errUnknownOp = errors.New("unknown copier op")

// SourceChanged names a copy that found a newer source object, so the workflow fails it without a retry.
type SourceChanged struct{ msg string }

func (e *SourceChanged) Error() string { return e.msg }

func nameError(err error) error {
	if errors.Is(err, source.ErrSourceChanged) {
		return &SourceChanged{msg: err.Error()}
	}
	return err
}

func newHandler(c source.Copier, landed source.ObjectReader, rates source.Rates) func(context.Context, event) (result, error) {
	return func(ctx context.Context, e event) (result, error) {
		switch e.Op {
		case "check":
			got := c.CheckAccess(ctx, e.Source)
			return result{Check: &got}, nil
		case "list":
			got, err := c.ListSource(ctx, e.Source, e.Dataset, e.Version)
			return result{Listing: &got}, err
		case "copy":
			return result{}, nameError(c.CopyItems(ctx, e.Source, e.Items))
		case "complete":
			return result{}, c.CompleteUpload(ctx, e.Complete)
		case "verify":
			return result{}, source.VerifySHA256(ctx, landed, c.Landing, e.Dataset, e.Version, e.SHA256)
		case "size":
			got, err := source.SizeVersion(ctx, landed, c.Landing, e.Prefix, e.Format, rates)
			return result{Sizing: &got}, err
		case "abort":
			n, err := c.AbortUploads(ctx, e.Dataset, e.Version)
			return result{Aborted: n}, err
		}
		return result{}, fmt.Errorf("%w %q", errUnknownOp, e.Op)
	}
}

func readMaxObjects(getenv func(string) string) int {
	n, err := strconv.Atoi(getenv("CEAP_IMPORT_MAX_OBJECTS"))
	if err != nil || n < 1 {
		return source.DefaultMax
	}
	return n
}

func readRates(getenv func(string) string) source.Rates {
	var r source.Rates
	if raw := getenv("CEAP_GLUE_RATES"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			log.Fatalf("start copier: CEAP_GLUE_RATES: %v", err)
		}
	}
	return r
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start copier: %v", err)
	}
	client := s3.NewFromConfig(awsCfg)
	transport, _ := http.DefaultTransport.(*http.Transport)
	fetch := &source.Fetcher{HTTP: source.NewSafeClient(net.DefaultResolver, transport.Clone()), S3: client,
		Landing: os.Getenv("CEAP_LANDING_BUCKET"), Account: os.Getenv("CEAP_ACCOUNT")}
	c := source.Copier{
		S3: client, Fetch: fetch, Landing: os.Getenv("CEAP_LANDING_BUCKET"), Account: os.Getenv("CEAP_ACCOUNT"),
		StageRegion: awsCfg.Region, MaxObjects: readMaxObjects(os.Getenv), ListBudget: 10 * time.Minute, Now: time.Now,
	}
	lambda.Start(newHandler(c, client, readRates(os.Getenv)))
}
