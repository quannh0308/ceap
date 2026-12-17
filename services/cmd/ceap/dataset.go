package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type datasetFlags struct {
	stage   string
	id      string
	format  string
	profile bool
	day     string
	version int
	args    []string
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) Sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseDatasetFlags(args []string) (datasetFlags, error) {
	var f datasetFlags
	fs := flag.NewFlagSet("dataset", flag.ContinueOnError)
	fs.StringVar(&f.stage, "stage", "", "stage name")
	fs.StringVar(&f.id, "id", "", "dataset id")
	fs.StringVar(&f.format, "format", "", "csv or parquet; default from the file extension")
	fs.BoolVar(&f.profile, "profile", false, "print the column profile")
	fs.StringVar(&f.day, "day", "", "run day yyyy-mm-dd; today in UTC by default")
	fs.IntVar(&f.version, "version", 0, "resume the upload in parts of this version")
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return f, fmt.Errorf("parse flags: %w", err)
		}
		args = fs.Args()
		if len(args) > 0 {
			f.args = append(f.args, args[0])
			args = args[1:]
		}
	}
	if err := config.ValidateStage(f.stage); err != nil {
		return f, err
	}
	return f, nil
}

func runDataset(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	f, err := parseDatasetFlags(args[1:])
	if err != nil || len(f.args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	endpoint, tokens, err := openSession(ctx, f.stage)
	if err == nil {
		var api *client.API
		api, err = client.NewAPI(http.DefaultClient, endpoint.APIURL, tokens.IDToken)
		if err == nil {
			return dispatchDataset(ctx, api, args[0], f)
		}
	}
	fmt.Fprintln(os.Stderr, err)
	return 1
}

func dispatchDataset(ctx context.Context, api *client.API, command string, f datasetFlags) int {
	var err error
	switch command {
	case "upload":
		err = uploadDataset(ctx, api, f, systemClock{}, os.Stdout, os.Stderr)
	case "show":
		err = showDataset(ctx, api, f.args[0], f.profile, os.Stdout)
	case "confirm":
		err = confirmDataset(ctx, api, f.args[0], terminal{in: bufio.NewReader(os.Stdin), out: os.Stderr}, os.Stdout)
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func pickFormat(path, format string) (gen.DatasetFormat, error) {
	if format == "" {
		format = strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	}
	switch gen.DatasetFormat(format) {
	case gen.Csv, gen.Parquet:
		return gen.DatasetFormat(format), nil
	default:
		return "", fmt.Errorf("format %q: use --format csv or --format parquet", format)
	}
}

func uploadDataset(ctx context.Context, api *client.API, f datasetFlags, clock client.Clock, stdout, stderr io.Writer) error {
	path := f.args[0]
	format, err := pickFormat(path, f.format)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if err := sendFile(ctx, api, f, format, file, info.Size(), clock, stderr); err != nil {
		return err
	}
	fetch := func(ctx context.Context) (gen.Dataset, error) { return api.FetchDataset(ctx, f.id) }
	d, err := client.WaitForDataset(ctx, fetch, clock, client.WaitLimit)
	if err != nil {
		return err
	}
	_ = json.NewEncoder(stdout).Encode(d)
	if d.Status == gen.FAILED {
		return fmt.Errorf("dataset %s version %d failed: %s", d.Id, d.Version, readString(d.Reason))
	}
	return nil
}

// sendFile posts a file up to 1 GiB in one request and puts a larger one in parts, which a rerun with --version resumes.
func sendFile(ctx context.Context, api *client.API, f datasetFlags, format gen.DatasetFormat, file *os.File, size int64, clock client.Clock, stderr io.Writer) error {
	version := f.version
	if version == 0 {
		reg := gen.DatasetRegistration{Id: f.id, Format: format, FileName: filepath.Base(file.Name()), Size: &size}
		registered, err := api.RegisterDataset(ctx, reg)
		if err != nil {
			return err
		}
		fmt.Fprintf(stderr, "registered %s version %d, uploading %d bytes\n", registered.Id, registered.Version, size)
		if registered.Upload != nil {
			return client.UploadFile(ctx, http.DefaultClient, *registered.Upload, reg.FileName, file, size)
		}
		version = registered.Version
	}
	u := client.PartUploader{API: api, Doer: http.DefaultClient, Clock: clock, Workers: client.PartWorkers, Tries: client.PartTries,
		Progress: func(done, total int) { fmt.Fprintf(stderr, "part %d of %d\n", done, total) }}
	if err := u.Upload(ctx, f.id, version, file); err != nil {
		return fmt.Errorf("%w; rerun with --version %d to upload only the missing parts", err, version)
	}
	return nil
}

func showDataset(ctx context.Context, api *client.API, id string, profile bool, stdout io.Writer) error {
	var out any
	var err error
	if profile {
		out, err = api.FetchDatasetProfile(ctx, id)
	} else {
		out, err = api.FetchDataset(ctx, id)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(out)
}

func confirmDataset(ctx context.Context, api *client.API, id string, p client.Prompter, stdout io.Writer) error {
	schema, err := client.ConfirmDataset(ctx, api, id, p, stdout)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(schema)
}

func readString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
