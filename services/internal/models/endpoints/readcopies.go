package endpoints

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// RepairReadCopies puts each recipe champion's read copy MODEL#<ref>/CHAMPION back in line with LIVE: a missing or
// stale copy of a live champion is written, and a copy a recipe wrote for a ref no live champion holds is deleted. A
// move stores LIVE first, so a write that failed after it is repaired here. It says what it changed, in words.
func (d DynamoState) RepairReadCopies(ctx context.Context) ([]string, error) {
	want, have, err := d.readCopies(ctx)
	if err != nil {
		return nil, err
	}
	var done []string
	for _, ref := range sortedKeys(want) {
		v := want[ref]
		if have[ref] == v {
			continue
		}
		_, err := d.DB.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(d.Table), Key: d.key(mr.ModelPrefix+ref, mr.ChampionKey),
			UpdateExpression: aws.String("SET version = :v, recipeCopy = :t"), ExpressionAttributeValues: map[string]types.AttributeValue{
				":v": &types.AttributeValueMemberN{Value: strconv.Itoa(v)}, ":t": &types.AttributeValueMemberBOOL{Value: true}}})
		if err != nil {
			return done, fmt.Errorf("repair the champion copy of %s: %w", ref, err)
		}
		done = append(done, fmt.Sprintf("wrote the champion copy of %s at version %d (it read %s)", ref, v, versionWords(have, ref)))
	}
	for _, ref := range sortedKeys(have) {
		if _, live := want[ref]; live {
			continue
		}
		_, err := d.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(d.Table), Key: d.key(mr.ModelPrefix+ref, mr.ChampionKey)})
		if err != nil {
			return done, fmt.Errorf("clear the champion copy of %s: %w", ref, err)
		}
		done = append(done, fmt.Sprintf("deleted the champion copy of %s at version %d: no live recipe champion holds it", ref, have[ref]))
	}
	return done, nil
}

// readCopies is, from one filtered scan, the version each live recipe champion's ref should read and the version
// each recipe-written copy reads.
func (d DynamoState) readCopies(ctx context.Context) (want, have map[string]int, err error) {
	want, have = map[string]int{}, map[string]int{}
	var start map[string]types.AttributeValue
	for {
		out, err := d.DB.Scan(ctx, &dynamodb.ScanInput{TableName: aws.String(d.Table), ExclusiveStartKey: start,
			FilterExpression: aws.String("(sk = :live AND begins_with(pk, :recipe) AND championModel.version > :zero) OR (sk = :champ AND recipeCopy = :t)"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":live": &types.AttributeValueMemberS{Value: mr.LiveKey},
				":recipe": &types.AttributeValueMemberS{Value: mr.RecipePrefix}, ":zero": &types.AttributeValueMemberN{Value: "0"},
				":champ": &types.AttributeValueMemberS{Value: mr.ChampionKey}, ":t": &types.AttributeValueMemberBOOL{Value: true}}})
		if err != nil {
			return nil, nil, fmt.Errorf("read the champion copies: %w", err)
		}
		for _, it := range out.Items {
			readCopyItem(it, want, have)
		}
		if out.LastEvaluatedKey == nil {
			return want, have, nil
		}
		start = out.LastEvaluatedKey
	}
}

func readCopyItem(it map[string]types.AttributeValue, want, have map[string]int) {
	pk, _ := it["pk"].(*types.AttributeValueMemberS)
	sk, _ := it["sk"].(*types.AttributeValueMemberS)
	if pk == nil || sk == nil {
		return
	}
	if sk.Value == mr.ChampionKey {
		have[strings.TrimPrefix(pk.Value, mr.ModelPrefix)] = number(it["version"])
		return
	}
	champ, _ := it["championModel"].(*types.AttributeValueMemberM)
	if champ == nil {
		return
	}
	if ref, _ := champ.Value["ref"].(*types.AttributeValueMemberS); ref != nil && ref.Value != "" {
		want[ref.Value] = number(champ.Value["version"])
	}
}

func number(av types.AttributeValue) int {
	n, _ := av.(*types.AttributeValueMemberN)
	if n == nil {
		return 0
	}
	v, _ := strconv.Atoi(n.Value)
	return v
}

func versionWords(have map[string]int, ref string) string {
	if v, ok := have[ref]; ok {
		return "version " + strconv.Itoa(v)
	}
	return "no copy"
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
