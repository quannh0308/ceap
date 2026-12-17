package source

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type Kind string

const (
	KindS3  Kind = "s3"
	KindURL Kind = "url"
)

type Target string

const (
	TargetIngest Target = "ingest"
	TargetLogs   Target = "logs"
)

type Access string

const (
	AccessBucketPolicy Access = "bucket-policy"
	AccessOpen         Access = "open"
)

const IDRule = "^[a-z][a-z0-9_-]{1,39}$"

var (
	idPattern     = regexp.MustCompile(IDRule)
	bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	accountRule   = regexp.MustCompile(`^\d{12}$`)

	ErrInvalid  = dataset.ErrInvalid
	ErrNotFound = fmt.Errorf("source not found: %w", dataset.ErrNotFound)
	ErrTaken    = fmt.Errorf("source id is taken: %w", dataset.ErrVersionTaken)
)

type FieldError = dataset.FieldError

// Source is a registered place that imports copy from: an S3 prefix or an https URL.
type Source struct {
	ID           string    `json:"id"`
	Unit         string    `json:"unit,omitempty"`
	Kind         Kind      `json:"kind"`
	Target       Target    `json:"target"`
	Bucket       string    `json:"bucket,omitempty"`
	Prefix       string    `json:"prefix,omitempty"`
	Include      string    `json:"include,omitempty"`
	Access       Access    `json:"access,omitempty"`
	OwnerAccount string    `json:"ownerAccount,omitempty"`
	Region       string    `json:"region,omitempty"`
	URL          string    `json:"url,omitempty"`
	URLs         []string  `json:"urls,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	Check        *Check    `json:"check,omitempty"`
}

// Check is the result of the last access check of a source.
type Check struct {
	OK        bool      `json:"ok"`
	CheckedAt time.Time `json:"checkedAt"`
	SampleKey string    `json:"sampleKey,omitempty"`
	Problems  []string  `json:"problems"`
}

// OpenBucket is an open data bucket the stage lists with its Region.
type OpenBucket struct {
	Bucket string `json:"bucket"`
	Region string `json:"region"`
}

// Stage holds the deploy-time facts that bound what a source may name.
type Stage struct {
	Region         string
	OpenBuckets    []OpenBucket
	SourceAccounts []string
	CopierRole     string
}

func ValidateSource(s Source, st Stage) (Source, error) {
	if !idPattern.MatchString(s.ID) {
		return s, &FieldError{Field: "id", Reason: "must match " + IDRule}
	}
	if s.Target != TargetIngest && s.Target != TargetLogs {
		return s, &FieldError{Field: "target", Reason: "must be ingest or logs"}
	}
	switch s.Kind {
	case KindS3:
		return validateS3(s, st)
	case KindURL:
		return s, validateURLs(s)
	}
	return s, &FieldError{Field: "kind", Reason: "must be s3 or url"}
}

func validateS3(s Source, st Stage) (Source, error) {
	if !bucketPattern.MatchString(s.Bucket) {
		return s, &FieldError{Field: "bucket", Reason: "must be an S3 bucket name"}
	}
	if strings.HasPrefix(s.Prefix, "/") {
		return s, &FieldError{Field: "prefix", Reason: "must not start with /"}
	}
	if s.Access == AccessOpen {
		i := slices.IndexFunc(st.OpenBuckets, func(b OpenBucket) bool { return b.Bucket == s.Bucket })
		if i < 0 {
			return s, &FieldError{Field: "bucket", Reason: s.Bucket + " is not in the stage list openBuckets; add it there and deploy"}
		}
		s.Region = st.OpenBuckets[i].Region
		return s, nil
	}
	if s.Access != AccessBucketPolicy {
		return s, &FieldError{Field: "access", Reason: "must be bucket-policy or open"}
	}
	if !accountRule.MatchString(s.OwnerAccount) {
		return s, &FieldError{Field: "ownerAccount", Reason: "a bucket-policy source needs the 12-digit account that owns the bucket"}
	}
	if !slices.Contains(st.SourceAccounts, s.OwnerAccount) {
		return s, &FieldError{Field: "ownerAccount", Reason: "account " + s.OwnerAccount + " is not in the stage list sourceAccounts; add it there and deploy"}
	}
	s.Region = st.Region
	return s, nil
}

// MaxURLs bounds the files one URL source lists, so its item and its manifest stay small.
const MaxURLs = 1000

// FileURLs are the files a URL source copies: its one URL, or its list.
func (s Source) FileURLs() []string {
	if len(s.URLs) > 0 {
		return s.URLs
	}
	return []string{s.URL}
}

func validateURLs(s Source) error {
	switch {
	case s.URL != "" && len(s.URLs) > 0:
		return &FieldError{Field: "urls", Reason: "give url or urls, not both"}
	case len(s.URLs) > MaxURLs:
		return &FieldError{Field: "urls", Reason: fmt.Sprintf("lists %d files; at most %d", len(s.URLs), MaxURLs)}
	case len(s.URLs) > 0 && s.SHA256 != "":
		return &FieldError{Field: "sha256", Reason: "is taken for one url only"}
	}
	names := map[string]bool{}
	for _, raw := range s.FileURLs() {
		if err := validateURL(raw, s.Target); err != nil {
			return err
		}
		name := path.Base(mustPath(raw))
		if names[name] {
			return &FieldError{Field: "urls", Reason: "two files are named " + name + "; each file lands under its own name"}
		}
		names[name] = true
	}
	return nil
}

func validateURL(raw string, target Target) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return &FieldError{Field: "url", Reason: "must be an https URL with a host and no user name"}
	}
	if target == TargetLogs && !IsLogFile(u.Path) {
		return &FieldError{Field: "url", Reason: "must name a log file: text, .jsonl, .gz, .zip or .tar.gz"}
	}
	if target != TargetLogs && DetectFormat(u.Path) == "" {
		return &FieldError{Field: "url", Reason: "must name a .csv, .csv.gz or .parquet file"}
	}
	return nil
}

type statement struct {
	Sid       string            `json:"Sid"`
	Effect    string            `json:"Effect"`
	Principal map[string]string `json:"Principal"`
	Action    any               `json:"Action"`
	Resource  string            `json:"Resource"`
	Condition map[string]any    `json:"Condition,omitempty"`
}

// BuildPolicy writes the bucket policy statements a company pastes so the copier reads the prefix and nothing else.
func BuildPolicy(s Source, copierRole string) string {
	if s.Kind != KindS3 || s.Access != AccessBucketPolicy {
		return ""
	}
	principal := map[string]string{"AWS": copierRole}
	doc := []statement{
		{Sid: "CeapReadPrefix", Effect: "Allow", Principal: principal, Action: []string{"s3:GetObject", "s3:GetObjectVersion"}, Resource: "arn:aws:s3:::" + s.Bucket + "/" + s.Prefix + "*"},
		{Sid: "CeapListPrefix", Effect: "Allow", Principal: principal, Action: "s3:ListBucket", Resource: "arn:aws:s3:::" + s.Bucket,
			Condition: map[string]any{"StringLike": map[string]string{"s3:prefix": s.Prefix + "*"}}},
	}
	key := []statement{{Sid: "CeapDecryptThroughS3", Effect: "Allow", Principal: principal, Action: "kms:Decrypt", Resource: "*",
		Condition: map[string]any{"StringEquals": map[string]string{"kms:ViaService": "s3." + s.Region + ".amazonaws.com"}}}}
	body, _ := json.MarshalIndent(map[string][]statement{"bucketPolicy": doc, "keyPolicyWhenSseKms": key}, "", "  ")
	return string(body)
}
