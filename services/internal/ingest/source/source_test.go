package source

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

var stage = Stage{Region: "us-east-1", OpenBuckets: []OpenBucket{{Bucket: "noaa-ghcn-pds", Region: "us-east-1"}}, SourceAccounts: []string{"111122223333"}}

func TestValidateSourceAcceptsOpenPolicyAndURLSources(t *testing.T) {
	open, err := ValidateSource(Source{ID: "noaa", Kind: KindS3, Target: TargetIngest, Bucket: "noaa-ghcn-pds", Prefix: "csv/by_year/", Access: AccessOpen}, stage)
	if err != nil || open.Region != "us-east-1" {
		t.Fatalf("open %+v %v", open, err)
	}
	if _, err := ValidateSource(Source{ID: "orders", Kind: KindS3, Target: TargetIngest, Bucket: "acme-data", Access: AccessBucketPolicy, OwnerAccount: "111122223333"}, stage); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateSource(Source{ID: "tlc", Kind: KindURL, Target: TargetIngest, URL: "https://d37ci6vzurychx.cloudfront.net/trip-data/x.parquet"}, stage); err != nil {
		t.Fatal(err)
	}
}

func TestValidateSourceRefusals(t *testing.T) {
	base := Source{ID: "orders", Kind: KindS3, Target: TargetIngest, Bucket: "acme-data", Access: AccessBucketPolicy, OwnerAccount: "111122223333"}
	tests := []struct {
		field  string
		reason string
		change func(*Source)
	}{
		{"id", "must match", func(s *Source) { s.ID = "X" }},
		{"target", "ingest or logs", func(s *Source) { s.Target = "both" }},
		{"kind", "s3 or url", func(s *Source) { s.Kind = "ftp" }},
		{"bucket", "bucket name", func(s *Source) { s.Bucket = "A" }},
		{"prefix", "must not start", func(s *Source) { s.Prefix = "/x" }},
		{"bucket", "not in the stage list openBuckets", func(s *Source) { s.Access, s.Bucket = AccessOpen, "nyc-tlc" }},
		{"access", "bucket-policy or open", func(s *Source) { s.Access = "public" }},
		{"ownerAccount", "needs the 12-digit account", func(s *Source) { s.OwnerAccount = "" }},
		{"ownerAccount", "not in the stage list sourceAccounts", func(s *Source) { s.OwnerAccount = "999999999999" }},
		{"url", "https", func(s *Source) { s.Kind, s.URL = KindURL, "http://example.com/a.csv" }},
		{"url", "https", func(s *Source) { s.Kind, s.URL = KindURL, "https://user@example.com/a.csv" }},
	}
	for _, tt := range tests {
		s := base
		tt.change(&s)
		_, err := ValidateSource(s, stage)
		var field *FieldError
		if !errors.As(err, &field) || field.Field != tt.field || !strings.Contains(field.Reason, tt.reason) || !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", tt.reason, err)
		}
	}
}

func TestBuildPolicyNamesTheCopierAndThePrefixOnly(t *testing.T) {
	s := Source{Kind: KindS3, Access: AccessBucketPolicy, Bucket: "acme-data", Prefix: "orders/", Region: "eu-west-1"}
	var doc map[string][]statement
	if err := json.Unmarshal([]byte(BuildPolicy(s, "arn:aws:iam::945304529654:role/ceap-dev-copier")), &doc); err != nil {
		t.Fatal(err)
	}
	read, list, key := doc["bucketPolicy"][0], doc["bucketPolicy"][1], doc["keyPolicyWhenSseKms"][0]
	if read.Resource != "arn:aws:s3:::acme-data/orders/*" || read.Principal["AWS"] != "arn:aws:iam::945304529654:role/ceap-dev-copier" {
		t.Fatalf("read %+v", read)
	}
	if list.Resource != "arn:aws:s3:::acme-data" || list.Condition["StringLike"].(map[string]any)["s3:prefix"] != "orders/*" {
		t.Fatalf("list %+v", list)
	}
	if key.Action != "kms:Decrypt" || key.Condition["StringEquals"].(map[string]any)["kms:ViaService"] != "s3.eu-west-1.amazonaws.com" {
		t.Fatalf("key %+v", key)
	}
	if BuildPolicy(Source{Kind: KindS3, Access: AccessOpen}, "r") != "" {
		t.Fatal("an open source needs no policy")
	}
}

func TestSelectObjectsKeepsOneFormatInTheIncludePattern(t *testing.T) {
	objs := []Object{{Key: "csv/by_year/1800.csv"}, {Key: "csv/by_year/1801.csv.gz"}, {Key: "csv/by_year/readme.txt"}, {Key: "csv/by_year/1900.csv"}, {Key: "csv/by_year/"}}
	kept, format, err := SelectObjects(objs, "csv/by_year/", "18*", 10)
	if err != nil || format != "csv" || len(kept) != 2 {
		t.Fatalf("kept %v %s %v", kept, format, err)
	}
	if _, _, err := SelectObjects(append(objs, Object{Key: "csv/by_year/1802.parquet"}), "csv/by_year/", "", 10); !errors.Is(err, ErrMixed) {
		t.Fatalf("mixed: %v", err)
	}
	if _, _, err := SelectObjects(objs, "csv/by_year/", "", 2); !errors.Is(err, ErrTooMany) || !strings.Contains(err.Error(), "3 objects, the cap is 2") {
		t.Fatalf("cap: %v", err)
	}
	if _, _, err := SelectObjects(objs, "csv/by_year/", "2?00.csv", 10); !errors.Is(err, ErrNoObjects) {
		t.Fatalf("none: %v", err)
	}
	if !MatchInclude("1?0?.csv", "1800.csv") || MatchInclude("1?0?.csv", "1800.csv.gz") || !MatchInclude("a.b*", "a.b/c") || MatchInclude("a.b", "axb") {
		t.Fatal("include pattern")
	}
}

func TestBuildPlanCopiesEveryByteOnceInAtMost10000Parts(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		size := rapid.Int64Range(0, MaxObjectBytes).Draw(rt, "size")
		p, err := BuildPlan([]Object{{Key: "in/a.csv", Size: size, ETag: "e"}}, "d", 2, "in/")
		if err != nil {
			rt.Fatal(err)
		}
		var covered int64
		for i, it := range p.Items {
			if it.Op == "part" && it.Range != rangeOf(i, size, p.Completes[0].PartSize) {
				rt.Fatalf("part %d range %s", i+1, it.Range)
			}
			covered += it.Size
		}
		if covered != size || len(p.Items) > MaxParts {
			rt.Fatalf("size %d covered %d in %d items", size, covered, len(p.Items))
		}
		if (size > PartSize) != (len(p.Completes) == 1) {
			rt.Fatalf("size %d completes %d", size, len(p.Completes))
		}
	})
}

func rangeOf(i int, size, part int64) string {
	lo, hi := int64(i)*part, min(int64(i+1)*part, size)-1
	return "bytes=" + itoa(lo) + "-" + itoa(hi)
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestBuildPlanNamesFlatLandingKeysAndRefusesHugeObjects(t *testing.T) {
	p, err := BuildPlan([]Object{{Key: "in/2024/01/a.csv", Size: PartSize + 1, ETag: "e"}}, "orders", 3, "in/")
	if err != nil || len(p.Items) != 2 || p.Completes[0].Dest != "imports/orders/3/data/2024__01__a.csv" || p.Items[1].Range != "bytes=536870912-536870912" {
		t.Fatalf("plan %+v %v", p, err)
	}
	p.SetUploadIDs(map[string]string{"imports/orders/3/data/2024__01__a.csv": "u1"})
	if p.Items[0].UploadID != "u1" || p.Completes[0].UploadID != "u1" {
		t.Fatalf("ids %+v", p)
	}
	if _, err := BuildPlan([]Object{{Key: "in/x.csv", Size: MaxObjectBytes + 1}}, "d", 1, "in/"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err %v", err)
	}
}

func TestEstimateCopyCountsStorageAndARegionChange(t *testing.T) {
	objs := []Object{{Key: "a.csv", Size: 15e9, ETag: "1"}}
	p, _ := BuildPlan(objs, "d", 1, "")
	same := EstimateCopy(p, objs, "us-east-1", "us-east-1")
	other := EstimateCopy(p, objs, "us-west-2", "us-east-1")
	if same.USD <= 0.09 || same.USD > 0.2 || other.USD-same.USD < 0.29 || len(other.Inputs) != len(same.Inputs)+1 {
		t.Fatalf("same %+v other %+v", same, other)
	}
	if same.ID != other.ID || len(same.ID) != 16 || same.Objects != 1 || same.Bytes != 15e9 || !strings.Contains(same.Inputs[0], "15.0 GB") {
		t.Fatalf("same %+v", same)
	}
	if formatBytes(12) != "12 bytes" {
		t.Fatal(formatBytes(12))
	}
}
