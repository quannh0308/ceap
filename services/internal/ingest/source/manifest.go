package source

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	PartSize       = int64(512) << 20
	MaxParts       = 10_000
	MaxObjectBytes = int64(5) << 40
	DefaultMax     = 100_000
)

var (
	ErrTooMany    = errors.New("the source has more objects than the import cap")
	ErrMixed      = errors.New("the source mixes CSV and Parquet")
	ErrNoObjects  = errors.New("no object under the prefix matches the include pattern and the allowed formats")
	ErrTooLarge   = errors.New("an object is larger than 5 TiB")
	ingestFormats = map[string]string{".csv": "csv", ".csv.gz": "csv", ".parquet": "parquet"}
)

// Object is one listed source object, pinned by its ETag.
type Object struct {
	Key       string `json:"key"`
	Size      int64  `json:"size"`
	ETag      string `json:"etag"`
	VersionID string `json:"versionId,omitempty"`

	LastModified time.Time `json:"lastModified,omitzero"`
	Ranges       bool      `json:"ranges,omitempty"`
}

// Item is one copy step: a whole object, or one byte range of a large object.
type Item struct {
	Op       string `json:"op"`
	Key      string `json:"key"`
	ETag     string `json:"etag"`
	Since    string `json:"since,omitempty"`
	Dest     string `json:"dest"`
	Size     int64  `json:"size"`
	Part     int    `json:"part,omitempty"`
	Range    string `json:"range,omitempty"`
	UploadID string `json:"uploadId,omitempty"`
}

// Complete is one large object whose parts are all copied before its upload ends.
type Complete struct {
	Key      string `json:"key"`
	Dest     string `json:"dest"`
	Size     int64  `json:"size"`
	Parts    int    `json:"parts"`
	PartSize int64  `json:"partSize"`
	UploadID string `json:"uploadId,omitempty"`
}

// PartSizeFor is 512 MiB, or the whole MiB that keeps the object within 10,000 parts.
func PartSizeFor(size int64) int64 { return partSizeFrom(PartSize, size) }

func partSizeFrom(base, size int64) int64 {
	const mib = int64(1) << 20
	need := (size + MaxParts - 1) / MaxParts
	return max(base, (need+mib-1)/mib*mib)
}

type Plan struct {
	Items     []Item     `json:"items"`
	Completes []Complete `json:"completes"`
}

// LandedFiles are the landing URIs the plan writes, one per object, in plan order: the files ingest reads.
func (p Plan) LandedFiles(landing string) []string {
	seen := map[string]bool{}
	out := []string{}
	for i := range p.Items {
		if dest := p.Items[i].Dest; !seen[dest] {
			seen[dest] = true
			out = append(out, "s3://"+landing+"/"+dest)
		}
	}
	return out
}

// MatchInclude reports whether the key after the prefix matches the pattern, where * is any text and ? one character.
func MatchInclude(pattern, rest string) bool {
	if pattern == "" {
		return true
	}
	var b strings.Builder
	b.WriteString("^")
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String()).MatchString(rest)
}

// DetectFormat names the ingest format of a key, or "" when ingest does not take it.
func DetectFormat(key string) string {
	lower := strings.ToLower(key)
	for _, ext := range []string{".csv.gz", ".csv", ".parquet"} {
		if strings.HasSuffix(lower, ext) {
			return ingestFormats[ext]
		}
	}
	return ""
}

// SelectObjects keeps the objects the include pattern and the ingest allowlist accept, and names their one format.
func SelectObjects(objs []Object, prefix, include string, maxObjects int) ([]Object, string, error) {
	var kept []Object
	format := ""
	for _, o := range objs {
		f := DetectFormat(o.Key)
		if f == "" || strings.HasSuffix(o.Key, "/") || !MatchInclude(include, strings.TrimPrefix(o.Key, prefix)) {
			continue
		}
		if format != "" && f != format {
			return nil, "", fmt.Errorf("%w: %s is %s after %s files", ErrMixed, o.Key, f, format)
		}
		format = f
		kept = append(kept, o)
	}
	switch {
	case len(kept) == 0:
		return nil, "", ErrNoObjects
	case len(kept) > maxObjects:
		return nil, "", fmt.Errorf("%w: %d objects, the cap is %d", ErrTooMany, len(kept), maxObjects)
	}
	return kept, format, nil
}

// DestKey names an object's landing copy: one flat folder, so ingest reads every file of the version.
func DestKey(dataset string, version int, prefix, key string) string {
	rest := strings.TrimPrefix(key, prefix)
	return fmt.Sprintf("%s%s/%d/data/%s", ImportsPrefix, dataset, version, strings.ReplaceAll(rest, "/", "__"))
}

const ImportsPrefix = "imports/"

func DataPrefix(dataset string, version int) string {
	return fmt.Sprintf("%s%s/%d/data/", ImportsPrefix, dataset, version)
}

func ManifestKey(dataset string, version int) string {
	return fmt.Sprintf("%s%s/%d/_manifest.json", ImportsPrefix, dataset, version)
}

func PlanKeys(dataset string, version int) (items, completes string) {
	base := fmt.Sprintf("%s%s/%d/_plan/", ImportsPrefix, dataset, version)
	return base + "items.json", base + "completes.json"
}

// BuildPlan splits each object into copy items: whole objects up to PartSize, PartSize ranges above it.
func BuildPlan(objs []Object, dataset string, version int, prefix string) (Plan, error) {
	p := Plan{Items: []Item{}, Completes: []Complete{}}
	for _, o := range objs {
		dest := DestKey(dataset, version, prefix, o.Key)
		if o.Size > MaxObjectBytes {
			return Plan{}, fmt.Errorf("%w: %s is %d bytes", ErrTooLarge, o.Key, o.Size)
		}
		if o.Size <= PartSize {
			p.Items = append(p.Items, Item{Op: "copy", Key: o.Key, ETag: o.ETag, Dest: dest, Size: o.Size})
			continue
		}
		part := PartSizeFor(o.Size)
		n := int((o.Size + part - 1) / part)
		p.Completes = append(p.Completes, Complete{Key: o.Key, Dest: dest, Size: o.Size, Parts: n, PartSize: part})
		for i := 1; i <= n; i++ {
			lo, hi := int64(i-1)*part, min(int64(i)*part, o.Size)-1
			p.Items = append(p.Items, Item{Op: "part", Key: o.Key, ETag: o.ETag, Dest: dest, Size: hi - lo + 1, Part: i, Range: fmt.Sprintf("bytes=%d-%d", lo, hi)})
		}
	}
	return p, nil
}

// SetUploadIDs puts each large object's multipart upload id on its parts and its complete step.
func (p *Plan) SetUploadIDs(ids map[string]string) {
	for i := range p.Items {
		p.Items[i].UploadID = ids[p.Items[i].Dest]
	}
	for i := range p.Completes {
		p.Completes[i].UploadID = ids[p.Completes[i].Dest]
	}
}
