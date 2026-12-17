package source

import (
	"testing"
	"time"
)

func TestIsLogFileTakesTextSyslogJSONAndArchivesOnly(t *testing.T) {
	for key, want := range map[string]bool{
		"a/app.log": true, "a/app.log.gz": true, "b.jsonl": true, "c.zip": true, "d.tar.gz": true, "messages": true,
		"x.csv": false, "x.csv.gz": false, "y.parquet": false, "dir/": false, "z.png": false,
	} {
		if got := IsLogFile(key); got != want {
			t.Errorf("IsLogFile(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestFilterNewKeepsFilesAfterTheOverlapLessTheLedger(t *testing.T) {
	mark := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	since := mark.Add(-time.Hour)
	objs := []Object{
		{Key: "old", ETag: "1", LastModified: since.Add(-time.Minute)},
		{Key: "at-cut", ETag: "1", LastModified: since},
		{Key: "late", ETag: "1", LastModified: mark.Add(-10 * time.Minute)},
		{Key: "same-time", ETag: "1", LastModified: mark},
		{Key: "read", ETag: "1", LastModified: mark.Add(-5 * time.Minute)},
		{Key: "rewritten", ETag: "2", LastModified: mark.Add(-5 * time.Minute)},
		{Key: "new", ETag: "1", LastModified: mark.Add(time.Minute)},
	}
	seen := map[string]string{"read": "1", "rewritten": "1", "same-time": "1"}
	kept, files := FilterNew(objs, LogFilter{Since: since, Seen: seen})
	var keys []string
	for _, o := range kept {
		keys = append(keys, o.Key)
	}
	want := []string{"late", "rewritten", "new"}
	if len(keys) != len(want) {
		t.Fatalf("kept %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("kept %v, want %v", keys, want)
		}
	}
	if !files[1].Rewritten || files[0].Rewritten || files[2].Rewritten {
		t.Fatalf("rewritten marks %+v", files)
	}
}

func TestFilterNewReadsEverythingOnTheFirstRun(t *testing.T) {
	kept, _ := FilterNew([]Object{{Key: "a", ETag: "1", LastModified: time.Now()}, {Key: "https://x/y.zip", ETag: "e"}}, LogFilter{})
	if len(kept) != 2 {
		t.Fatalf("kept %d", len(kept))
	}
}

func TestValidateSourceTakesLogFilesOnlyForTheLogsTarget(t *testing.T) {
	logs := Source{ID: "hdfs_v1", Kind: KindURL, Target: TargetLogs, URL: "https://zenodo.org/records/8196385/files/HDFS_v1.zip"}
	if _, err := ValidateSource(logs, Stage{}); err != nil {
		t.Fatalf("logs zip: %v", err)
	}
	logs.Target = TargetIngest
	if _, err := ValidateSource(logs, Stage{}); err == nil {
		t.Fatal("an ingest source took a zip")
	}
	csv := Source{ID: "t", Kind: KindURL, Target: TargetLogs, URL: "https://x.org/a.csv"}
	if _, err := ValidateSource(csv, Stage{}); err == nil {
		t.Fatal("a logs source took a csv")
	}
}
