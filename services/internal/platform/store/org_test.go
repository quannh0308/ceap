package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

type table struct {
	items map[string]map[string]types.AttributeValue
	txs   int
	err   error
}

func newTable() *table { return &table{items: map[string]map[string]types.AttributeValue{}} }

func textOf(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	if v, ok := item[name].(*types.AttributeValueMemberN); ok {
		return v.Value
	}
	return ""
}

func tableKey(item map[string]types.AttributeValue) string {
	return textOf(item, "pk") + "|" + textOf(item, "sk")
}

func (f *table) holds(cond *string, values, old map[string]types.AttributeValue) bool {
	switch {
	case cond == nil:
		return true
	case *cond == "attribute_not_exists(pk)":
		return old == nil
	case *cond == "attribute_exists(pk)":
		return old != nil
	case *cond == "rev = :rev":
		return old != nil && textOf(old, "rev") == textOf(values, ":rev")
	}
	return false
}

func (f *table) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if !f.holds(in.ConditionExpression, in.ExpressionAttributeValues, f.items[tableKey(in.Item)]) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	f.items[tableKey(in.Item)] = in.Item
	return &dynamodb.PutItemOutput{}, f.err
}

func (f *table) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.items[tableKey(in.Key)]}, f.err
}

func (f *table) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	if !f.holds(in.ConditionExpression, in.ExpressionAttributeValues, f.items[tableKey(in.Key)]) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	delete(f.items, tableKey(in.Key))
	return &dynamodb.DeleteItemOutput{}, f.err
}

func (f *table) UpdateItem(context.Context, *dynamodb.UpdateItemInput, ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	return nil, errors.New("not used")
}

func (f *table) TransactWriteItems(_ context.Context, in *dynamodb.TransactWriteItemsInput, _ ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	for _, it := range in.TransactItems {
		if !f.holds(it.Put.ConditionExpression, it.Put.ExpressionAttributeValues, f.items[tableKey(it.Put.Item)]) {
			return nil, &types.TransactionCanceledException{}
		}
	}
	for _, it := range in.TransactItems {
		f.items[tableKey(it.Put.Item)] = it.Put.Item
	}
	f.txs++
	return &dynamodb.TransactWriteItemsOutput{}, f.err
}

func (f *table) BatchGetItem(context.Context, *dynamodb.BatchGetItemInput, ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	return &dynamodb.BatchGetItemOutput{}, nil
}

func (f *table) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	attr, _, _ := strings.Cut(*in.KeyConditionExpression, " ")
	want, prefix := textOf(in.ExpressionAttributeValues, ":pk"), textOf(in.ExpressionAttributeValues, ":u")
	out := []map[string]types.AttributeValue{}
	for _, it := range f.items {
		if textOf(it, attr) == want && strings.HasPrefix(textOf(it, "sk"), prefix) {
			out = append(out, it)
		}
	}
	if in.Select == types.SelectCount {
		return &dynamodb.QueryOutput{Count: int32(len(out))}, f.err
	}
	return &dynamodb.QueryOutput{Items: out, Count: int32(len(out))}, f.err
}

func TestOrgRecordsRoundTripWithTheirKeys(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	if err := s.PutOrg(ctx, org.Org{ID: org.DefaultOrg, Name: "Example Group", Root: org.RootUnit, Created: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOrg(ctx, org.Org{ID: org.DefaultOrg}); !errors.Is(err, org.ErrExists) {
		t.Fatalf("second org: %v", err)
	}
	root := org.Unit{ID: org.RootUnit, Org: org.DefaultOrg, Path: []string{org.RootUnit}, Name: "Example Group", Kind: "organization", Rev: 1}
	care := org.Unit{ID: "u_care", Org: org.DefaultOrg, Parent: org.RootUnit, Path: []string{org.RootUnit, "u_care"}, Name: "Customer care", Kind: "team", Rev: 1}
	for _, u := range []org.Unit{root, care} {
		if err := s.PutUnit(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	if it := db.items["UNIT#u_care|META"]; textOf(it, "path") != "/u_root/u_care" || textOf(it, "gsi1pk") != "ORGUNITS#default" || textOf(it, "depth") != "2" {
		t.Fatalf("unit item: %v", it)
	}
	o, found, err := s.GetOrg(ctx, org.DefaultOrg)
	if err != nil || !found || o.Root != org.RootUnit || !o.Created.Equal(at) {
		t.Fatalf("org: %+v %v %v", o, found, err)
	}
	units, err := s.ListUnits(ctx, org.DefaultOrg)
	if err != nil || len(units) != 2 {
		t.Fatalf("units: %+v %v", units, err)
	}
	tree := org.BuildTree(units)
	if u, _ := tree.Unit("u_care"); u.PathKey() != "/u_root/u_care/" || u.Parent != org.RootUnit {
		t.Fatalf("decoded unit: %+v", u)
	}
}

func TestSaveUnitsIsOneConditionalTransaction(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	a := org.Unit{ID: "u_a", Org: org.DefaultOrg, Path: []string{org.RootUnit, "u_a"}, Name: "A", Kind: "team", Rev: 1}
	b := org.Unit{ID: "u_b", Org: org.DefaultOrg, Path: []string{org.RootUnit, "u_a", "u_b"}, Name: "B", Kind: "team", Rev: 1}
	_ = s.PutUnit(ctx, a)
	_ = s.PutUnit(ctx, b)
	a.Rev, b.Rev = 2, 3
	if err := s.SaveUnits(ctx, []org.Unit{a, b}); !errors.Is(err, org.ErrConflict) || textOf(db.items["UNIT#u_a|META"], "rev") != "1" {
		t.Fatalf("stale rev wrote: %v", err)
	}
	b.Rev = 2
	if err := s.SaveUnits(ctx, []org.Unit{a, b}); err != nil || db.txs != 1 {
		t.Fatalf("save: %v %d", err, db.txs)
	}
	if err := s.DeleteUnit(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUnit(ctx, a); !errors.Is(err, org.ErrConflict) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestMembersRoundTrip(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	mb := org.Member{Sub: "sub-1", Unit: "u_care", Role: org.Approver, Email: "mai@example.com", By: "sub-0", At: at}
	if err := s.PutMember(ctx, mb); err != nil {
		t.Fatal(err)
	}
	if err := s.PutNewMember(ctx, mb); !errors.Is(err, org.ErrExists) {
		t.Fatalf("second role: %v", err)
	}
	mine, _ := s.ListMemberships(ctx, "sub-1")
	theirs, _ := s.ListUnitMembers(ctx, "u_care")
	if len(mine) != 1 || mine[0].Unit != "u_care" || mine[0].Role != org.Approver || len(theirs) != 1 || theirs[0].Sub != "sub-1" || !theirs[0].At.Equal(at) {
		t.Fatalf("members: %+v %+v", mine, theirs)
	}
	if err := s.DeleteMember(ctx, "sub-1", "u_care"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMember(ctx, "sub-1", "u_care"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("delete twice: %v", err)
	}
}

func TestPeopleOwnersGrantsAndMode(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	_ = s.PutPerson(ctx, org.DefaultOrg, org.Person{Sub: "sub-1", Email: "mai@example.com"})
	_ = s.PutPerson(ctx, org.DefaultOrg, org.Person{Sub: "sub-1", Email: "changed@example.com"})
	if people, err := s.ListPeople(ctx, org.DefaultOrg); err != nil || len(people) != 1 || people[0].Email != "mai@example.com" {
		t.Fatalf("people: %+v %v", people, err)
	}
	if err := s.PutOwner(ctx, org.Owner{Kind: "dataset", ID: "paysim", Unit: org.RootUnit, At: at}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOwner(ctx, org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}); !errors.Is(err, org.ErrExists) {
		t.Fatalf("second owner: %v", err)
	}
	if it := db.items["DATASET#paysim|OWNER"]; textOf(it, "gsi2pk") != "UNITOBJ#u_root" || textOf(it, "gsi2sk") != "DATASET#paysim" {
		t.Fatalf("owner item: %v", it)
	}
	if o, found, _ := s.GetOwner(ctx, "dataset", "paysim"); !found || o.Unit != org.RootUnit {
		t.Fatalf("owner: %+v", o)
	}
	if n, err := s.CountUnitObjects(ctx, org.RootUnit); err != nil || n != 1 {
		t.Fatalf("count: %d %v", n, err)
	}
	checkGrantsAndMode(t, db, s)
}

func checkGrantsAndMode(t *testing.T, db *table, s *Orgs) {
	t.Helper()
	ctx := context.Background()
	db.items["GRANT#DATASET#paysim|UNIT#u_retail"] = map[string]types.AttributeValue{"pk": stringValue("GRANT#DATASET#paysim"), "sk": stringValue("UNIT#u_retail"),
		"level": stringValue("use"), "joinHashed": &types.AttributeValueMemberBOOL{Value: true}, "expires": stringValue("2027-03-15T00:00:00Z")}
	if gs, err := s.ListGrants(ctx, "dataset", "paysim"); err != nil || len(gs) != 1 || gs[0].Unit != "u_retail" || !gs[0].JoinHashed || gs[0].Expires.Year() != 2027 {
		t.Fatalf("grants: %+v %v", gs, err)
	}
	if err := s.PutNewMode(ctx, org.ModeLog); err != nil {
		t.Fatal(err)
	}
	if err := s.PutNewMode(ctx, org.ModeOn); !errors.Is(err, org.ErrExists) {
		t.Fatalf("second switch: %v", err)
	}
	if m, found, _ := s.GetMode(ctx); !found || m != org.ModeLog {
		t.Fatalf("mode: %v", m)
	}
	_ = s.PutMode(ctx, org.ModeOn)
	if m, _, _ := s.GetMode(ctx); m != org.ModeOn {
		t.Fatalf("mode after put: %v", m)
	}
}

func TestOrgManagerAndDeciderOverTheTable(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	_ = s.PutOrg(ctx, org.Org{ID: org.DefaultOrg, Name: "Example Group", Root: org.RootUnit})
	_ = s.PutUnit(ctx, org.Unit{ID: org.RootUnit, Org: org.DefaultOrg, Path: []string{org.RootUnit}, Name: "Example Group", Kind: "organization", Rev: 1})
	_ = s.PutPerson(ctx, org.DefaultOrg, org.Person{Sub: "linh", Email: "linh@example.com"})
	_ = s.PutMember(ctx, org.Member{Sub: "linh", Unit: org.RootUnit, Role: org.Admin})
	mg := NewOrgManager(db, "t", "dev")
	u, err := mg.AddUnit(ctx, "linh", org.RootUnit, "Retail", "business unit")
	if err != nil || u.ID != "u_retail" {
		t.Fatalf("add: %+v %v", u, err)
	}
	if _, err := mg.MoveUnit(ctx, "linh", "u_retail", org.RootUnit); err == nil {
		t.Fatal("moved to the same parent")
	}
	_ = s.PutOwner(ctx, org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_retail"})
	d := access.NewDecider(mg.Resolver, s, nil)
	if got, err := d.Decide(ctx, "linh", access.Object{Kind: "dataset", ID: "paysim"}, org.Approve); err != nil || !got.Allow {
		t.Fatalf("decide: %+v %v", got, err)
	}
	if strings.Count(strings.Join(keys(db), " "), "AUDIT#dev") != 1 {
		t.Fatalf("audit entries: %v", keys(db))
	}
}

func keys(db *table) []string {
	out := []string{}
	for k := range db.items {
		out = append(out, k)
	}
	return out
}

func TestExperimentCapsAreWrittenOnTheUnitMetaOnlyWhenSet(t *testing.T) {
	db, ctx := newTable(), context.Background()
	s := NewOrgs(db, "t")
	u := org.Unit{ID: "u_a", Org: org.DefaultOrg, Path: []string{org.RootUnit, "u_a"}, Name: "A", Kind: "team", Rev: 1}
	u.SetLimits(org.Limits{GlueUSDMonth: ptrTo(10.0)})
	_ = s.PutUnit(ctx, u)
	meta := db.items["UNIT#u_a|META"]
	if _, set := meta["experimentUsd"]; set || textOf(meta, "experimentTrials") != "" {
		t.Fatalf("an unset cap must leave the spec defaults: %v", meta)
	}
	trials := 4
	u.SetLimits(org.Limits{ExperimentUSD: ptrTo(3.5), ExperimentTrials: &trials})
	u.Rev = 2
	if err := s.SaveUnits(ctx, []org.Unit{u}); err != nil {
		t.Fatal(err)
	}
	meta = db.items["UNIT#u_a|META"]
	if textOf(meta, "experimentUsd") != "3.5" || textOf(meta, "experimentTrials") != "4" {
		t.Fatalf("caps: %v", meta)
	}
	units, _ := s.ListUnits(ctx, org.DefaultOrg)
	for _, got := range units {
		if got.ID == "u_a" && (*got.Limits().ExperimentUSD != 3.5 || *got.Limits().ExperimentTrials != 4) {
			t.Fatalf("read back: %+v", got.Limits())
		}
	}
}

func ptrTo[T any](v T) *T { return &v }
