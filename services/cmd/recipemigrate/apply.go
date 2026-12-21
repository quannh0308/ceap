package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const (
	StepWritten   = "written"
	StepUnchanged = "unchanged"
	StepConflict  = "conflict"
	StepReverted  = "reverted"
	StepRefused   = "refused"
)

type DB interface {
	mr.DynamoAPI
}

type Objects interface {
	mr.ObjectAPI
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// Migrator writes the recipes of the entries through the recipe store, with a backup of each old champion item.
type Migrator struct {
	Store   *mr.Store
	DB      DB
	Objects Objects
	Table   string
	Bucket  string
}

// Result is what one run did to one entry, and how many items or files it wrote.
type Result struct {
	RecipeID string `json:"recipeId"`
	Shape    string `json:"shape"`
	Family   string `json:"family"`
	Step     string `json:"step"`
	Writes   int    `json:"writes"`
	Words    string `json:"words"`
}

// BackupKey is the migration's own backup of one recipe: the source and the old champion item it read before writing.
func BackupKey(recipeID string) string { return "recipes/" + recipeID + "/backup/migration.json" }

type backupFile struct {
	RecipeID string          `json:"recipeId"`
	Shape    string          `json:"shape"`
	From     string          `json:"from"`
	OldItem  json.RawMessage `json:"oldItem"`
	Pointer  []string        `json:"pointer,omitempty"`
}

// Migrate writes recipe version 1, the model version and the live pointer of one entry, and writes nothing that is
// already there: a second run reports every entry unchanged.
func (m *Migrator) Migrate(ctx context.Context, e *Entry) (Result, error) {
	res := Result{RecipeID: e.RecipeID, Shape: e.Shape, Family: e.Family}
	conflict, err := m.writeVersion(ctx, e, &res)
	if err != nil || conflict {
		return res, err
	}
	if err := m.writeModel(ctx, e, &res); err != nil {
		return res, err
	}
	if err := m.writePointer(ctx, e, &res); err != nil {
		return res, err
	}
	res.Step, res.Words = StepUnchanged, "already migrated; nothing written"
	if res.Writes > 0 {
		res.Step, res.Words = StepWritten, fmt.Sprintf("wrote recipe version 1%s and the live pointer", modelWords(e))
	}
	return res, nil
}

func (m *Migrator) writeVersion(ctx context.Context, e *Entry, res *Result) (conflict bool, err error) {
	body, err := e.Recipe.Encode()
	if err != nil {
		return false, err
	}
	v, err := m.Store.GetVersion(ctx, e.RecipeID, 1)
	switch {
	case errors.Is(err, mr.ErrNotFound):
		if err := m.writeBackup(ctx, e); err != nil {
			return false, err
		}
		if err := m.Store.PutVersion(ctx, e.Recipe, mr.Version{Version: 1, MadeBy: By, MadeHow: MadeHow}); err != nil {
			return false, err
		}
		res.Writes += 2
		return false, nil
	case err != nil:
		return false, err
	case v.MadeHow != MadeHow || v.Body != string(body):
		res.Step, res.Words = StepConflict, fmt.Sprintf("recipe version 1 is already stored (made by %s) and differs from what this run would write; nothing written", v.MadeBy)
		return true, nil
	}
	return false, nil
}

func (m *Migrator) writeModel(ctx context.Context, e *Entry, res *Result) error {
	if e.Model == nil {
		return nil
	}
	_, err := m.Store.GetModel(ctx, e.RecipeID, e.Model.Version)
	if !errors.Is(err, mr.ErrNotFound) {
		return err
	}
	if err := m.Store.PutModel(ctx, e.RecipeID, *e.Model); err != nil {
		return err
	}
	res.Writes++
	return nil
}

func (m *Migrator) writePointer(ctx context.Context, e *Entry, res *Result) error {
	_, err := m.Store.GetLive(ctx, e.RecipeID)
	if !errors.Is(err, mr.ErrNotFound) {
		return err
	}
	to := mr.Pointer{RecipeVersion: 1}
	if e.Champion && e.Model != nil {
		to.ModelVersion = e.Model.Version
	}
	if _, err := m.Store.Move(ctx, mr.MoveRequest{RecipeID: e.RecipeID, Kind: mr.MoveAccept, To: to, By: By, Reason: "migrated from " + e.From}); err != nil {
		return err
	}
	res.Writes += 3
	return nil
}

func modelWords(e *Entry) string {
	switch {
	case e.Model == nil:
		return " (no trained model)"
	case e.Champion:
		return fmt.Sprintf(", model version %d as the champion", e.Model.Version)
	}
	return fmt.Sprintf(", model version %d (not a champion)", e.Model.Version)
}

func (m *Migrator) writeBackup(ctx context.Context, e *Entry) error {
	b := backupFile{RecipeID: e.RecipeID, Shape: e.Shape, From: e.From, OldItem: json.RawMessage("null")}
	if e.OldItem != nil {
		raw, err := itemJSON(e.OldItem)
		if err != nil {
			return err
		}
		b.OldItem = raw
	}
	if e.Champion && e.Model != nil && e.Model.Ref != "" {
		b.Pointer = []string{mr.ModelPrefix + e.Model.Ref, mr.ChampionKey}
	}
	body, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("encode the backup of %s: %w", e.RecipeID, err)
	}
	_, err = m.Objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(m.Bucket), Key: aws.String(BackupKey(e.RecipeID)), Body: bytes.NewReader(body),
		ContentType: aws.String("application/json")})
	if err != nil {
		return fmt.Errorf("write the backup of %s: %w", e.RecipeID, err)
	}
	return nil
}

// Revert puts back what one migration wrote: the old champion item from the backup, and no recipe items. It refuses a
// recipe that was used since: more than one version, a run, or a move that the migration did not make.
func (m *Migrator) Revert(ctx context.Context, e *Entry) (Result, error) {
	res := Result{RecipeID: e.RecipeID, Shape: e.Shape, Family: e.Family}
	pk := mr.RecipePrefix + e.RecipeID
	items, err := m.recipeItems(ctx, pk)
	if err != nil {
		return res, err
	}
	if len(items) == 0 {
		res.Step, res.Words = StepUnchanged, "not migrated; nothing to put back"
		return res, nil
	}
	if why := usedSince(items); why != "" {
		res.Step, res.Words = StepRefused, why
		return res, nil
	}
	b, err := m.readBackup(ctx, e.RecipeID)
	if err != nil {
		return res, err
	}
	put := ""
	if len(b.Pointer) == 2 {
		if err := m.restorePointer(ctx, b); err != nil {
			return res, err
		}
		res.Writes++
		put = fmt.Sprintf(" and put back %s from %s", b.Pointer[0], BackupKey(e.RecipeID))
	}
	for _, it := range items {
		if _, err := m.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(m.Table), Key: map[string]types.AttributeValue{"pk": it["pk"], "sk": it["sk"]}}); err != nil {
			return res, fmt.Errorf("delete %s: %w", e.RecipeID, err)
		}
		res.Writes++
	}
	index := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "RECIPES#" + e.Family}, "sk": &types.AttributeValueMemberS{Value: pk}}
	if _, err := m.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(m.Table), Key: index}); err != nil {
		return res, fmt.Errorf("delete the index row of %s: %w", e.RecipeID, err)
	}
	res.Writes++
	res.Step, res.Words = StepReverted, fmt.Sprintf("deleted %d recipe items and the index row%s", len(items), put)
	return res, nil
}

func usedSince(items []map[string]types.AttributeValue) string {
	for _, it := range items {
		sk := str(it["sk"])
		switch {
		case hasPrefix(sk, mr.VersionPrefix) && sk != mr.VersionPrefix+"000001":
			return "the recipe has a newer version than the migration's; not reverted"
		case hasPrefix(sk, mr.RunPrefix):
			return "the recipe has runs since the migration; not reverted"
		case hasPrefix(sk, mr.MovePrefix) && str(it["by"]) != By:
			return "the live pointer moved since the migration; not reverted"
		case hasPrefix(sk, mr.VersionPrefix) && str(it["madeHow"]) != MadeHow:
			return "recipe version 1 was not made by the migration; not reverted"
		}
	}
	return ""
}

func (m *Migrator) restorePointer(ctx context.Context, b backupFile) error {
	key := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: b.Pointer[0]}, "sk": &types.AttributeValueMemberS{Value: b.Pointer[1]}}
	if string(b.OldItem) == "null" {
		_, err := m.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(m.Table), Key: key})
		return err
	}
	item, err := jsonItem(b.OldItem)
	if err != nil {
		return err
	}
	_, err = m.DB.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(m.Table), Item: item})
	if err != nil {
		return fmt.Errorf("put back %s: %w", b.Pointer[0], err)
	}
	return nil
}

func (m *Migrator) readBackup(ctx context.Context, recipeID string) (backupFile, error) {
	out, err := m.Objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(m.Bucket), Key: aws.String(BackupKey(recipeID))})
	if err != nil {
		return backupFile{}, fmt.Errorf("read the backup of %s: %w", recipeID, err)
	}
	defer out.Body.Close()
	raw, err := io.ReadAll(out.Body)
	if err != nil {
		return backupFile{}, fmt.Errorf("read the backup of %s: %w", recipeID, err)
	}
	var b backupFile
	if err := json.Unmarshal(raw, &b); err != nil {
		return backupFile{}, fmt.Errorf("decode the backup of %s: %w", recipeID, err)
	}
	return b, nil
}

func (m *Migrator) recipeItems(ctx context.Context, pk string) ([]map[string]types.AttributeValue, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(m.Table), KeyConditionExpression: aws.String("pk = :p"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: pk}}, ConsistentRead: aws.Bool(true)}
	var items []map[string]types.AttributeValue
	for {
		out, err := m.DB.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query %s: %w", pk, err)
		}
		items = append(items, out.Items...)
		if out.LastEvaluatedKey == nil {
			return items, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func hasPrefix(s, p string) bool { return len(s) >= len(p) && s[:len(p)] == p }

func str(av types.AttributeValue) string {
	switch v := av.(type) {
	case *types.AttributeValueMemberS:
		return v.Value
	case *types.AttributeValueMemberN:
		return v.Value
	}
	return ""
}

// GreenRuns counts the passed train and score runs of a recipe; its old schedule may go only after two.
func (m *Migrator) GreenRuns(ctx context.Context, recipeID string) (int, error) {
	items, err := m.recipeItems(ctx, mr.RecipePrefix+recipeID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		if hasPrefix(str(it["sk"]), mr.RunPrefix) && str(it["state"]) == mr.RunPassed {
			n++
		}
	}
	return n, nil
}
