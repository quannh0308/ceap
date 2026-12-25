package modelrecipe

import (
	"context"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestTheFakeRefusesAnEmptyBeginsWithAsDynamoDBDoes(t *testing.T) {
	_, db, _ := newTestStore()
	_, err := db.Query(context.Background(), &dynamodb.QueryInput{KeyConditionExpression: aws.String("pk = :p AND begins_with(sk, :s)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: "X"}, ":s": &types.AttributeValueMemberS{Value: ""}}})
	if err == nil || !strings.Contains(err.Error(), "empty string value") {
		t.Fatalf("an empty begins_with value was accepted: %v", err)
	}
}

func TestAQueryWithNoPrefixReadsTheWholePartition(t *testing.T) {
	s, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{RecipeID: "any-recipe", Table: "t1"}
	other := Recipe{RecipeID: "other-recipe", Table: "t1"}
	for _, m := range []struct {
		r Recipe
		v int
	}{{r, 2}, {r, 3}, {other, 1}} {
		model := smModel(m.v, true)
		model.Ref = m.r.RecipeID
		if err := s.RecordLineage(ctx, m.r, model); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.LineageOf(ctx, "t1", 3)
	if err != nil || len(got) != 3 {
		t.Fatalf("data version 3 lists %d models (%v)", len(got), err)
	}
	if none, err := s.LineageOf(ctx, "t1", 9); err != nil || len(none) != 0 {
		t.Fatalf("an unused data version lists %+v (%v)", none, err)
	}
}
