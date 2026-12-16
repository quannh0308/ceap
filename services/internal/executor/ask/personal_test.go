package ask

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
)

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
)

type fakePersonal struct {
	values          map[string]string
	err             error
	dataset, column string
	hashes          []string
}

func (f *fakePersonal) ReadValues(_ context.Context, datasetID, column string, hashes []string) (map[string]string, error) {
	f.dataset, f.column, f.hashes = datasetID, column, hashes
	return f.values, f.err
}

type fakeSTS struct {
	in  *sts.AssumeRoleInput
	err error
}

func (f *fakeSTS) AssumeRole(_ context.Context, in *sts.AssumeRoleInput, _ ...func(*sts.Options)) (*sts.AssumeRoleOutput, error) {
	f.in = in
	return &sts.AssumeRoleOutput{Credentials: &ststypes.Credentials{AccessKeyId: aws.String("AKIA"), SecretAccessKey: aws.String("s"), SessionToken: aws.String("t")}}, f.err
}

func newTagged(s *fakeSTS, rows *fakeRows, gotDataset *string) *TaggedPersonal {
	return &TaggedPersonal{
		STS: s, RoleARN: "arn:aws:iam::1:role/ceap-dev-personal-read", Catalog: "s3tablescatalog/ceap-dev-personal",
		Runner: func(creds aws.CredentialsProvider, datasetID string) QueryRunner {
			c, _ := creds.Retrieve(context.Background())
			if c.SessionToken != "t" {
				panic("the personal query does not run with the tagged session")
			}
			*gotDataset = datasetID
			return rows
		},
	}
}

func TestTaggedPersonalTagsTheSessionAndReadsOneTable(t *testing.T) {
	s, rows, ds := &fakeSTS{}, &fakeRows{rows: [][]string{{hashA, "an@example.com"}}}, ""
	got, err := newTagged(s, rows, &ds).ReadValues(context.Background(), "bank_clients", "email", []string{hashA, hashB})
	if err != nil || got[hashA] != "an@example.com" || ds != "bank_clients" {
		t.Fatalf("values %v, dataset %s, err %v", got, ds, err)
	}
	if len(s.in.Tags) != 1 || aws.ToString(s.in.Tags[0].Key) != "dataset" || aws.ToString(s.in.Tags[0].Value) != "bank_clients" {
		t.Fatalf("tags %+v", s.in.Tags)
	}
	want := `SELECT hash, max(value) FROM "s3tablescatalog/ceap-dev-personal"."ceap"."ds_bank_clients" WHERE column_name = 'email' AND hash IN ('` + hashA + `', '` + hashB + `') GROUP BY hash`
	if rows.sql != want || aws.ToInt32(s.in.DurationSeconds) != 900 || aws.ToString(s.in.RoleSessionName) != "executor-bank_clients" {
		t.Fatalf("sql %s, input %+v", rows.sql, s.in)
	}
}

func TestTaggedPersonalRefusesBadInput(t *testing.T) {
	ds := ""
	for _, c := range []struct{ dataset, column, hash string }{
		{"bank_clients; DROP", "email", hashA},
		{"bank_clients", "email'", hashA},
		{"bank_clients", "email", "' OR 1=1 --"},
	} {
		s := &fakeSTS{}
		if _, err := newTagged(s, &fakeRows{}, &ds).ReadValues(context.Background(), c.dataset, c.column, []string{c.hash}); !errors.Is(err, ErrBadPersonalRead) || s.in != nil {
			t.Fatalf("%+v: err = %v, assumed %v", c, err, s.in != nil)
		}
	}
}

func TestTaggedPersonalErrors(t *testing.T) {
	ds := ""
	s := &fakeSTS{}
	if got, err := newTagged(s, &fakeRows{}, &ds).ReadValues(context.Background(), "bank_clients", "email", nil); err != nil || len(got) != 0 || s.in != nil {
		t.Fatalf("no hashes: %v %v assumed %v", got, err, s.in != nil)
	}
	if _, err := newTagged(&fakeSTS{err: errBoom}, &fakeRows{}, &ds).ReadValues(context.Background(), "bank_clients", "email", []string{hashA}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := newTagged(&fakeSTS{}, &fakeRows{err: errBoom}, &ds).ReadValues(context.Background(), "bank_clients", "email", []string{hashA}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if _, err := newTagged(&fakeSTS{}, &fakeRows{rows: [][]string{{"x"}}}, &ds).ReadValues(context.Background(), "bank_clients", "email", []string{hashA}); !errors.Is(err, errContactsRows) {
		t.Fatalf("err = %v", err)
	}
}
