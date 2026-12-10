package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type tokenDynamo struct {
	puts      []map[string]types.AttributeValue
	updates   []*dynamodb.UpdateItemInput
	updateErr error
}

func (f *tokenDynamo) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return &dynamodb.QueryOutput{Items: f.puts[1:]}, nil
}

func (f *tokenDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.puts = append(f.puts, in.Item)
	return &dynamodb.PutItemOutput{}, nil
}

func (f *tokenDynamo) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{}, nil
}

func (f *tokenDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.updates = append(f.updates, in)
	return &dynamodb.UpdateItemOutput{Attributes: f.puts[0]}, f.updateErr
}

func TestDynamoTokensWritesBothItemsAndUsesOneConditionalUpdate(t *testing.T) {
	db := &tokenDynamo{}
	tokens := &DynamoTokens{Client: db, Table: "t"}
	tok, _, err := IssueToken(context.Background(), tokens, fixedApprovers{"review-request/ana": true}, newTokenRequest(), "ana", tokenNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(db.puts) != 2 || db.puts[1]["pk"].(*types.AttributeValueMemberS).Value != "GRANTER#ana" || db.puts[1]["hash"] != nil {
		t.Fatalf("puts = %v", db.puts)
	}
	listed, err := tokens.ListTokens(context.Background(), "ana")
	if err != nil || len(listed) != 1 || listed[0].ID != tok.ID {
		t.Fatalf("list = %+v, %v", listed, err)
	}
	used, err := tokens.UseToken(context.Background(), tok.ID, tok.Hash, TokenScope{ProgramID: "review-request", Tool: ToolStartRun}, tokenNow)
	if err != nil || used.ID != tok.ID {
		t.Fatalf("use = %+v, %v", used, err)
	}
	cond := aws.ToString(db.updates[0].ConditionExpression)
	for _, part := range []string{"usesLeft > :zero", "revoked = :no", "expiresAt > :now", "#hash = :hash", "contains(tools, :tool)"} {
		if !strings.Contains(cond, part) {
			t.Fatalf("condition %q lacks %q", cond, part)
		}
	}
	if err := tokens.RevokeToken(context.Background(), "ana", tok.ID); err != nil || len(db.updates) != 3 {
		t.Fatalf("revoke: %v, updates %d", err, len(db.updates))
	}
}

func TestDynamoTokensErrors(t *testing.T) {
	db := &tokenDynamo{updateErr: &types.ConditionalCheckFailedException{}}
	tokens := &DynamoTokens{Client: db, Table: "t"}
	_, _, _ = IssueToken(context.Background(), tokens, fixedApprovers{"review-request/ana": true}, newTokenRequest(), "ana", tokenNow)
	if err := tokens.RevokeToken(context.Background(), "bob", "tk_1"); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("revoke err = %v", err)
	}
	if _, err := tokens.UseToken(context.Background(), "tk_1", nil, TokenScope{}, tokenNow); err == nil {
		t.Fatal("want the condition error")
	}
	db.updateErr = errors.New("down")
	if err := tokens.RevokeToken(context.Background(), "ana", "tk_1"); err == nil || errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("revoke down err = %v", err)
	}
}
