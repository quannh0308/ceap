package dataset

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Status string

const (
	StatusPendingUpload Status = "PENDING_UPLOAD"
	StatusListing       Status = "LISTING"
	StatusEstimated     Status = "ESTIMATED"
	StatusCopying       Status = "COPYING"
	StatusIngesting     Status = "INGESTING"
	StatusProfiling     Status = "PROFILING"
	StatusReady         Status = "READY"
	StatusFailed        Status = "FAILED"
)

type Format string

const (
	FormatCSV     Format = "csv"
	FormatParquet Format = "parquet"
)

const (
	IDRule         = "^[a-z][a-z0-9_]{1,39}$"
	FileNameRule   = "^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$"
	MaxUploadBytes = int64(1) << 30
	UploadTTL      = 15 * time.Minute
)

var (
	idPattern       = regexp.MustCompile(IDRule)
	fileNamePattern = regexp.MustCompile(FileNameRule)

	ErrInvalid      = errors.New("invalid request")
	ErrNotFound     = errors.New("dataset not found")
	ErrBusy         = errors.New("dataset version is still being ingested")
	ErrVersionTaken = errors.New("dataset version was registered by another request")
	ErrNotReady     = errors.New("dataset version is not ready")
	ErrQueryFailed  = errors.New("profile query failed")
)

type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return fmt.Sprintf("%s: %s", e.Field, e.Reason) }

func (e *FieldError) Unwrap() error { return ErrInvalid }

type StatusError struct {
	ID      string
	Version int
	Status  Status
	Err     error
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("dataset %s version %d is %s: %s", e.ID, e.Version, e.Status, e.Err)
}

func (e *StatusError) Unwrap() error { return e.Err }

// Skip is one step after ingest that did not run on a version, with why.
type Skip struct {
	Step   string `dynamodbav:"step" json:"step"`
	Reason string `dynamodbav:"reason" json:"reason"`
}

// Kind is how a dataset grows: a snapshot (the empty kind) makes a new version per load, an append dataset adds
// runs to version 1.
type Kind string

const (
	KindSnapshot Kind = "snapshot"
	KindAppend   Kind = "append"
)

type Dataset struct {
	ID            string
	Version       int
	Kind          Kind
	Runs          int
	RunRows       int64
	Format        Format
	FileName      string
	Status        Status
	Table         string
	RowCount      int64
	ColumnCount   int
	Reason        string
	ChecksSkipped string
	Skipped       []Skip
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Schema        Schema
	Costs         []StepCost
	Refusal       *Refusal
	Multipart     *MultipartUpload
	Expected      *Expected
	FlowStartedAt time.Time
	Execution     string
}

// Expected is the sizing estimate of a version's steps, written when its rows are counted.
type Expected struct {
	Rows                                    int64
	IngestMinutes, ProfileMinutes           float64
	IngestTimeoutMinutes, ProfileTimeoutMin int
}

// StepCost is what the budget gate held for one heavy step of a version, and what the step really cost.
type StepCost struct {
	Step                           string
	Estimate                       float64
	Actual                         float64
	HasActual                      bool
	DPUSeconds                     float64
	ReservedAt, StartedAt, EndedAt time.Time
	RunSeconds, Attempt, Runs      int
}

// Refusal is a heavy step the budget gate stopped before it started.
type Refusal struct {
	Step, Unit, UnitName, Message string
	Limit, Used, Estimate         float64
}

type Registration struct {
	ID       string
	Format   Format
	FileName string
	Size     int64
}

type Upload struct {
	URL       string
	Fields    map[string]string
	ExpiresAt time.Time
}

type TopValue struct {
	Value string
	Count int64
}

type ColumnProfile struct {
	Name          string
	Type          string
	RowCount      int64
	NullCount     int64
	NonNullCount  int64
	DistinctCount int64
	Min           *string
	Max           *string
	Mean          *float64
	TopValues     []TopValue
	Masked        bool
	Charts        *Charts
	EstimateNote  string
}

// EmptyStrings is how many rows hold a blank string, read from the top values.
func (c *ColumnProfile) EmptyStrings() int64 {
	for _, v := range c.TopValues {
		if strings.TrimSpace(v.Value) == "" {
			return v.Count
		}
	}
	return 0
}

// Blanks is how many rows are empty: null or a blank string.
func (c *ColumnProfile) Blanks() int64 { return c.NullCount + c.EmptyStrings() }

type Charts struct {
	Histogram  *Histogram
	RowsPerDay []DayCount
}

type Histogram struct {
	Low    float64 `json:"low"`
	High   float64 `json:"high"`
	Counts []int64 `json:"counts"`
	Below  int64   `json:"below"`
	Above  int64   `json:"above"`
	Empty  int64   `json:"empty"`
}

type DayCount struct {
	Day   string `json:"day"`
	Count int64  `json:"count"`
}

type Repository interface {
	GetLatestDataset(ctx context.Context, id string) (Dataset, error)
	PutDatasetVersion(ctx context.Context, d Dataset) error
	GetDatasetVersion(ctx context.Context, id string, version int) (Dataset, error)
	PutSchema(ctx context.Context, id string, version int, s Schema) error
}

type Presigner interface {
	PresignUpload(ctx context.Context, key string, maxBytes int64, ttl time.Duration) (Upload, error)
}

type ProfileReader interface {
	ReadProfile(ctx context.Context, id string, version int) ([]ColumnProfile, error)
}

func ValidateDatasetID(id string) error {
	if !idPattern.MatchString(id) {
		return &FieldError{Field: "id", Reason: "must match " + IDRule}
	}
	return nil
}

func ValidateRegistration(req Registration) error {
	if err := ValidateDatasetID(req.ID); err != nil {
		return err
	}
	if req.Format != FormatCSV && req.Format != FormatParquet {
		return &FieldError{Field: "format", Reason: "must be csv or parquet"}
	}
	if !fileNamePattern.MatchString(req.FileName) {
		return &FieldError{Field: "fileName", Reason: "must match " + FileNameRule}
	}
	return nil
}

func UploadKey(id string, version int, fileName string) string {
	return fmt.Sprintf("uploads/%s/%d/%s", id, version, fileName)
}

func TableName(id string) string {
	return "ceap.ds_" + id
}

func (s Status) IsBusy() bool {
	return s == StatusIngesting || s == StatusProfiling || s == StatusListing || s == StatusCopying
}

// RegisterImportVersion registers the next version of a dataset for an import, which lists its source first.
func RegisterImportVersion(ctx context.Context, repo Repository, id, from string, now time.Time) (Dataset, error) {
	if err := ValidateDatasetID(id); err != nil {
		return Dataset{}, err
	}
	version, err := chooseNextVersion(ctx, repo, id)
	if err != nil {
		return Dataset{}, err
	}
	d := Dataset{ID: id, Version: version, FileName: from, Status: StatusListing, Table: TableName(id), CreatedAt: now.UTC(), UpdatedAt: now.UTC()}
	if err := repo.PutDatasetVersion(ctx, d); err != nil {
		return Dataset{}, fmt.Errorf("register the import of %s: %w", id, err)
	}
	return d, nil
}

func RegisterDataset(ctx context.Context, repo Repository, p Presigner, req Registration, now time.Time) (Dataset, Upload, error) {
	if err := ValidateRegistration(req); err != nil {
		return Dataset{}, Upload{}, err
	}
	version, err := chooseNextVersion(ctx, repo, req.ID)
	if err != nil {
		return Dataset{}, Upload{}, err
	}
	upload, err := p.PresignUpload(ctx, UploadKey(req.ID, version, req.FileName), MaxUploadBytes, UploadTTL)
	if err != nil {
		return Dataset{}, Upload{}, fmt.Errorf("register dataset %s: %w", req.ID, err)
	}
	upload.ExpiresAt = now.Add(UploadTTL).UTC()
	d := Dataset{
		ID:        req.ID,
		Version:   version,
		Format:    req.Format,
		FileName:  req.FileName,
		Status:    StatusPendingUpload,
		Table:     TableName(req.ID),
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}
	if err := repo.PutDatasetVersion(ctx, d); err != nil {
		return Dataset{}, Upload{}, fmt.Errorf("register dataset %s: %w", req.ID, err)
	}
	return d, upload, nil
}

func chooseNextVersion(ctx context.Context, repo Repository, id string) (int, error) {
	latest, err := repo.GetLatestDataset(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return 1, nil
	}
	if err != nil {
		return 0, fmt.Errorf("register dataset %s: %w", id, err)
	}
	if latest.Status.IsBusy() {
		return 0, &StatusError{ID: id, Version: latest.Version, Status: latest.Status, Err: ErrBusy}
	}
	return latest.Version + 1, nil
}

func ReadDataset(ctx context.Context, repo Repository, id string) (Dataset, error) {
	if err := ValidateDatasetID(id); err != nil {
		return Dataset{}, err
	}
	d, err := repo.GetLatestDataset(ctx, id)
	if err != nil {
		return Dataset{}, fmt.Errorf("read dataset %s: %w", id, err)
	}
	return d, nil
}

func ReadDatasetProfile(ctx context.Context, repo Repository, r ProfileReader, id string) (Dataset, []ColumnProfile, error) {
	d, err := ReadDataset(ctx, repo, id)
	if err != nil {
		return Dataset{}, nil, err
	}
	if d.Status != StatusReady {
		return d, nil, &StatusError{ID: id, Version: d.Version, Status: d.Status, Err: ErrNotReady}
	}
	columns, err := r.ReadProfile(ctx, id, d.Version)
	if err != nil {
		return d, nil, fmt.Errorf("read profile %s version %d: %w", id, d.Version, err)
	}
	return d, MaskProfile(columns, d.Schema), nil
}

func MaskProfile(cols []ColumnProfile, s Schema) []ColumnProfile {
	out := make([]ColumnProfile, len(cols))
	copy(out, cols)
	for i := range out {
		if slices.Contains(s.PIIColumns, out[i].Name) {
			out[i].Min, out[i].Max, out[i].Mean, out[i].TopValues, out[i].Charts, out[i].Masked = nil, nil, nil, nil, nil, true
		}
	}
	return out
}
