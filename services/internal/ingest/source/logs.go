package source

import (
	"context"
	"fmt"
	"path"
	"strings"
	"time"
)

// DefaultMaxLogs is the logs target's object cap: a prefix with more keys needs an S3 Inventory report.
const DefaultMaxLogs = 5_000_000

var logSuffixes = []string{".log", ".txt", ".jsonl", ".json", ".out", ".syslog", ".gz", ".zip", ".tar.gz", ".tgz"}

// IsLogFile names the keys the logs target reads: text, syslog or JSON lines, plain or in .gz, .zip and .tar.gz.
func IsLogFile(key string) bool {
	lower := strings.ToLower(key)
	if strings.HasSuffix(lower, "/") || DetectFormat(lower) != "" {
		return false
	}
	for _, s := range logSuffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return !strings.Contains(path.Base(lower), ".")
}

// LogFilter is what a log run already read: the watermark less the overlap, and the ledger of keys with their ETags.
type LogFilter struct {
	Since      time.Time
	Seen       map[string]string
	MaxObjects int
}

// LogFile is one file a log run reads, kept for the ledger write after the run is READY.
type LogFile struct {
	Key          string    `json:"key"`
	ETag         string    `json:"etag"`
	LastModified time.Time `json:"lastModified"`
	Rewritten    bool      `json:"rewritten,omitempty"`
}

// FilterNew keeps the log files modified after the watermark less the overlap whose key and ETag the ledger lacks;
// a key the ledger holds with another ETag was rewritten after it was read, so it is read again.
func FilterNew(objs []Object, f LogFilter) ([]Object, []LogFile) {
	var kept []Object
	var files []LogFile
	for _, o := range objs {
		if !o.LastModified.IsZero() && !o.LastModified.After(f.Since) {
			continue
		}
		seen, ok := f.Seen[o.Key]
		if ok && seen == o.ETag {
			continue
		}
		kept = append(kept, o)
		files = append(files, LogFile{Key: o.Key, ETag: o.ETag, LastModified: o.LastModified, Rewritten: ok})
	}
	return kept, files
}

// ListLogs lists a logs source, keeps only new files, plans their copy into run r's landing prefix and writes the
// manifest with the files for the ledger. A run with no new files writes nothing and lists zero objects.
func (c Copier) ListLogs(ctx context.Context, s Source, dataset string, run int, f LogFilter) (Listing, error) {
	objs, err := c.listLogObjects(ctx, s, f.MaxObjects)
	if err != nil {
		return Listing{}, err
	}
	kept, files := FilterNew(objs, f)
	if len(kept) == 0 {
		return Listing{Format: "logs", Estimate: Estimate{}}, nil
	}
	plan, err := c.planLogs(s, kept, dataset, run)
	if err != nil {
		return Listing{}, err
	}
	if err := c.openUploads(ctx, &plan); err != nil {
		return Listing{}, err
	}
	itemsKey, doneKey := PlanKeys(dataset, run)
	manifest := map[string]any{"source": s.ID, "format": "logs", "objects": kept, "files": plan.LandedFiles(c.Landing), "logfiles": files}
	for key, body := range map[string]any{ManifestKey(dataset, run): manifest, itemsKey: plan.Items, doneKey: plan.Completes} {
		if err := c.putJSON(ctx, key, body); err != nil {
			return Listing{}, err
		}
	}
	est := EstimateCopy(plan, kept, s.Region, c.StageRegion)
	return Listing{Objects: est.Objects, Bytes: est.Bytes, Format: "logs", Items: len(plan.Items), Completes: len(plan.Completes), Estimate: est,
		ItemsKey: itemsKey, DoneKey: doneKey, DataURI: "s3://" + c.Landing + "/" + DataPrefix(dataset, run)}, nil
}

func (c Copier) listLogObjects(ctx context.Context, s Source, maxObjects int) ([]Object, error) {
	if s.Kind == KindURL {
		var out []Object
		for _, raw := range s.FileURLs() {
			r, err := HeadURL(ctx, c.Fetch.HTTP, raw)
			if err != nil {
				return nil, err
			}
			out = append(out, Object{Key: r.URL, Size: r.Length, ETag: r.ETag, Ranges: r.Ranges})
		}
		return out, nil
	}
	lister := c
	lister.MaxObjects = max(maxObjects, 1) / 4
	all, err := lister.listAll(ctx, s)
	if err != nil {
		return nil, err
	}
	var out []Object
	for _, o := range all {
		if IsLogFile(o.Key) && MatchInclude(s.Include, strings.TrimPrefix(o.Key, s.Prefix)) {
			out = append(out, o)
		}
	}
	if len(out) > maxObjects {
		return nil, fmt.Errorf("%w: %d log files, the logs cap is %d; give the source an S3 Inventory report", ErrTooMany, len(out), maxObjects)
	}
	return out, nil
}

func (c Copier) planLogs(s Source, kept []Object, dataset string, run int) (Plan, error) {
	if s.Kind != KindURL {
		return BuildPlan(kept, dataset, run, s.Prefix)
	}
	all := Plan{Items: []Item{}, Completes: []Complete{}}
	for _, o := range kept {
		r := Remote{URL: o.Key, Length: o.Size, ETag: o.ETag, Ranges: o.Ranges}
		plan, err := planURLWith(r, dataset, run, IsLogFile)
		if err != nil {
			return Plan{}, err
		}
		all.Items = append(all.Items, plan.Items...)
		all.Completes = append(all.Completes, plan.Completes...)
	}
	return all, nil
}
