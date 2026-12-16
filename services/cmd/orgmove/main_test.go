package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func s(v string) *types.AttributeValueMemberS { return &types.AttributeValueMemberS{Value: v} }

type fakeTable struct{ items, catalog []item }

func (f fakeTable) Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	return &dynamodb.ScanOutput{Items: f.items}, nil
}

func (f fakeTable) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	out := []item{}
	for _, it := range f.catalog {
		if readS(it, "gsi1pk") == readS(in.ExpressionAttributeValues, ":pk") {
			out = append(out, it)
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

type fakePool struct{ users, approvers []cognitotypes.UserType }

func user(sub, email string) cognitotypes.UserType {
	return cognitotypes.UserType{Attributes: []cognitotypes.AttributeType{{Name: aws.String("sub"), Value: aws.String(sub)}, {Name: aws.String("email"), Value: aws.String(email)}}}
}

func (f fakePool) ListUsers(context.Context, *cognitoidentityprovider.ListUsersInput, ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.ListUsersOutput, error) {
	return &cognitoidentityprovider.ListUsersOutput{Users: f.users}, nil
}

func (f fakePool) ListUsersInGroup(context.Context, *cognitoidentityprovider.ListUsersInGroupInput, ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.ListUsersInGroupOutput, error) {
	return &cognitoidentityprovider.ListUsersInGroupOutput{Users: f.approvers}, nil
}

type fakeSecrets struct{ created []string }

func (f *fakeSecrets) GetSecretValue(context.Context, *secretsmanager.GetSecretValueInput, ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error) {
	return &secretsmanager.GetSecretValueOutput{SecretString: aws.String("k")}, nil
}

func (f *fakeSecrets) CreateSecret(_ context.Context, in *secretsmanager.CreateSecretInput, _ ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error) {
	if len(f.created) > 0 {
		return nil, &smtypes.ResourceExistsException{}
	}
	f.created = append(f.created, aws.ToString(in.Name))
	return &secretsmanager.CreateSecretOutput{}, nil
}

func devTable() fakeTable {
	return fakeTable{
		items: []item{
			{"pk": s("DATASET#paysim"), "sk": s("VERSION#000001")}, {"pk": s("DATASET#paysim"), "sk": s("VERSION#000002")},
			{"pk": s("DATASET#olist"), "sk": s("VERSION#000001")}, {"pk": s("PROGRAM#p1"), "sk": s("RUN#r1")}, {"pk": s("PROGRAM#p1"), "sk": s("VERSION#000001")},
			{"pk": s("MODEL#fraud-risk"), "sk": s("CHAMPION")}, {"pk": s("MODEL#fraud-risk"), "sk": s("VERSION#000003")},
			{"pk": s("MEMO#m1"), "sk": s("V#000001")}, {"pk": s("REPORT#r1"), "sk": s("V#000001")}, {"pk": s("MEMOS#INDEX"), "sk": s("LIST")},
			{"pk": s("NEED#olist"), "sk": s("OWNER"), "channel": s("webhook"), "url": s("https://hooks.example.com/x"), "secretName": s("ceap/dev/owner/olist")},
			{"pk": s("NEED#paysim"), "sk": s("OWNER"), "channel": s("webhook"), "url": s("https://hooks.example.com/x"), "secretName": s("ceap/dev/owner/paysim")},
		},
		catalog: []item{{"gsi1pk": s("CATALOG#DATASET"), "gsi1sk": s("paysim#VERSION#000002")}, {"gsi1pk": s("CATALOG#PROGRAM"), "gsi1sk": s("p1#VERSION#000001")}},
	}
}

func devPool() fakePool {
	return fakePool{users: []cognitotypes.UserType{user("s1", "admin@example.com"), user("s2", "tuan@example.com")}, approvers: []cognitotypes.UserType{user("s1", "admin@example.com")}}
}

func TestDryRunPrintsThePlanAndWritesNothing(t *testing.T) {
	m, out := orgtest.NewMem(), &bytes.Buffer{}
	o := options{stage: "dev", table: "t", pool: "p", name: "Example Group", dryRun: true}
	if err := run(context.Background(), out, devTable(), devPool(), &fakeSecrets{}, m, o); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"owner items, dataset: 2 (olist, paysim)", "owner items, total: 6", "admin@example.com", "future scientists of the root unit: 1", "decideProposal", "root unit data owner channel: webhook https://hooks.example.com/x", "nothing was written"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if len(m.Owners)+len(m.Members)+len(m.Orgs) != 0 {
		t.Fatal("a dry run wrote")
	}
}

func TestMoveWritesThenASecondRunWritesZero(t *testing.T) {
	m, sm, ctx := orgtest.NewMem(), &fakeSecrets{}, context.Background()
	o := options{stage: "dev", table: "t", pool: "p"}
	out := &bytes.Buffer{}
	if err := run(ctx, out, devTable(), devPool(), sm, m, o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "owner: wrote 6, already there 0") || m.Enforce != org.ModeLog || m.Units[org.RootUnit].Channel() == nil || m.Units[org.RootUnit].Channel().SecretName != "ceap/dev/unit/u_root/owner-webhook" || len(sm.created) != 1 {
		t.Fatalf("first run:\n%s %+v", out, m.Units[org.RootUnit])
	}
	out.Reset()
	if err := run(ctx, out, devTable(), devPool(), sm, m, o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "owner: wrote 0, already there 6") || !strings.Contains(out.String(), "member: wrote 0, already there 2") {
		t.Fatalf("second run:\n%s", out)
	}
}

func TestEmptyApproversStopsBeforeAnyWrite(t *testing.T) {
	m := orgtest.NewMem()
	pool := devPool()
	pool.approvers = nil
	err := run(context.Background(), &bytes.Buffer{}, devTable(), pool, &fakeSecrets{}, m, options{stage: "dev", table: "t", pool: "p"})
	if !errors.Is(err, org.ErrNoAdmin) || len(m.Units) != 0 {
		t.Fatalf("%v %d", err, len(m.Units))
	}
}

func TestOptions(t *testing.T) {
	if _, err := readOptions([]string{"--stage", "dev"}); err == nil {
		t.Fatal("pool is required")
	}
	o, err := readOptions([]string{"--stage", "dev", "--pool", "p", "--dry-run"})
	if err != nil || o.table != "ceap-dev-state" || !o.dryRun {
		t.Fatalf("%+v %v", o, err)
	}
}
