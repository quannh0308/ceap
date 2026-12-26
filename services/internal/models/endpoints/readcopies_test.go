package endpoints

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// copiesDB holds items by "pk|sk"; its Scan applies the read-copy filter's meaning.
type copiesDB struct {
	DynamoAPI
	items map[string]map[string]types.AttributeValue
}

func s(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }
func n(v string) types.AttributeValue { return &types.AttributeValueMemberN{Value: v} }

func (c *copiesDB) Scan(context.Context, *dynamodb.ScanInput, ...func(*dynamodb.Options)) (*dynamodb.ScanOutput, error) {
	out := &dynamodb.ScanOutput{}
	for _, it := range c.items {
		sk := it["sk"].(*types.AttributeValueMemberS).Value
		champ, _ := it["championModel"].(*types.AttributeValueMemberM)
		live := sk == "LIVE" && champ != nil && number(champ.Value["version"]) > 0
		copied, _ := it["recipeCopy"].(*types.AttributeValueMemberBOOL)
		if live || (sk == "CHAMPION" && copied != nil && copied.Value) {
			out.Items = append(out.Items, it)
		}
	}
	return out, nil
}

func (c *copiesDB) key(k map[string]types.AttributeValue) string {
	return k["pk"].(*types.AttributeValueMemberS).Value + "|" + k["sk"].(*types.AttributeValueMemberS).Value
}

func (c *copiesDB) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if aws.ToString(in.UpdateExpression) != "SET version = :v, recipeCopy = :t" {
		panic(aws.ToString(in.UpdateExpression))
	}
	c.items[c.key(in.Key)] = map[string]types.AttributeValue{"pk": in.Key["pk"], "sk": in.Key["sk"],
		"version": in.ExpressionAttributeValues[":v"], "recipeCopy": in.ExpressionAttributeValues[":t"]}
	return &dynamodb.UpdateItemOutput{}, nil
}

func (c *copiesDB) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	delete(c.items, c.key(in.Key))
	return &dynamodb.DeleteItemOutput{}, nil
}

func liveItem(recipe, ref, version string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": s("RECIPE#" + recipe), "sk": s("LIVE"), "championModel": &types.AttributeValueMemberM{
		Value: map[string]types.AttributeValue{"ref": s(ref), "version": n(version)}}}
}

func copyItem(ref, version string, recipe bool) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": s("MODEL#" + ref), "sk": s("CHAMPION"), "version": n(version), "recipeCopy": &types.AttributeValueMemberBOOL{Value: recipe}}
}

func TestTheCheckRepairsReadCopiesAMoveFailedToWrite(t *testing.T) {
	db := &copiesDB{items: map[string]map[string]types.AttributeValue{
		"RECIPE#missing|LIVE":      liveItem("missing", "missing", "2"),
		"RECIPE#stale|LIVE":        liveItem("stale", "stale-ref", "3"),
		"MODEL#stale-ref|CHAMPION": copyItem("stale-ref", "1", true),
		"RECIPE#fine|LIVE":         liveItem("fine", "fine", "4"),
		"MODEL#fine|CHAMPION":      copyItem("fine", "4", true),
		"RECIPE#retired|LIVE":      liveItem("retired", "", "0"),
		"MODEL#retired|CHAMPION":   copyItem("retired", "5", true),
		"MODEL#glue-only|CHAMPION": copyItem("glue-only", "7", false),
	}}
	done, err := DynamoState{DB: db, Table: "t"}.RepairReadCopies(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(done) != 3 || !strings.Contains(strings.Join(done, "; "), "champion copy of missing at version 2 (it read no copy)") {
		t.Fatalf("done %q", done)
	}
	for k, want := range map[string]string{"MODEL#missing|CHAMPION": "2", "MODEL#stale-ref|CHAMPION": "3", "MODEL#fine|CHAMPION": "4", "MODEL#glue-only|CHAMPION": "7"} {
		if it := db.items[k]; it == nil || number(it["version"]) == 0 || it["version"].(*types.AttributeValueMemberN).Value != want {
			t.Fatalf("%s: %v", k, it)
		}
	}
	if _, ok := db.items["MODEL#retired|CHAMPION"]; ok {
		t.Fatal("a copy no live champion holds must be deleted")
	}
	again, _ := DynamoState{DB: db, Table: "t"}.RepairReadCopies(context.Background())
	if len(again) != 0 || !slices.Equal(again, []string(nil)) {
		t.Fatalf("a second check changes nothing, got %q", again)
	}
}
