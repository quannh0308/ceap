package modelrecipe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/oklog/ulid/v2"
)

const (
	MoveAccept      = "accept"
	MoveAutoPromote = "auto_promote"
	MoveRollback    = "rollback"
	MoveRetire      = "retire"
)

var MoveKinds = []string{MoveAccept, MoveAutoPromote, MoveRollback, MoveRetire}

type Pointer struct {
	RecipeVersion int `json:"recipeVersion" dynamodbav:"recipeVersion"`
	ModelVersion  int `json:"modelVersion" dynamodbav:"modelVersion"`
}

type MoveRequest struct {
	RecipeID string
	Kind     string
	To       Pointer
	By       string
	Reason   string
}

type MoveRecord struct {
	SK        string    `json:"-" dynamodbav:"sk"`
	Kind      string    `json:"kind" dynamodbav:"kind"`
	From      *Pointer  `json:"from,omitempty" dynamodbav:"from,omitempty"`
	To        Pointer   `json:"to" dynamodbav:"to"`
	By        string    `json:"by" dynamodbav:"by"`
	Reason    string    `json:"reason" dynamodbav:"reason"`
	At        time.Time `json:"at" dynamodbav:"at"`
	BackupKey string    `json:"backupKey,omitempty" dynamodbav:"backupKey,omitempty"`
}

var ErrBadMove = errors.New("the move is not allowed")

// ErrFollowUp is a move whose LIVE pointer is stored while a write after it failed: the move happened, and the
// error says what was not written.
var ErrFollowUp = errors.New("the move is live, but a write after it failed")

type backup struct {
	RecipeID string   `json:"recipeId"`
	Live     *Live    `json:"live"`
	Version  *Version `json:"version,omitempty"`
	At       string   `json:"at"`
}

func (s *Store) Move(ctx context.Context, req MoveRequest) (MoveRecord, error) {
	old, hasOld, err := s.readLive(ctx, req.RecipeID)
	if err != nil {
		return MoveRecord{}, err
	}
	next, err := s.planMove(ctx, req, old, hasOld)
	if err != nil {
		return MoveRecord{}, err
	}
	now := s.Now().UTC()
	rec := MoveRecord{SK: MovePrefix + now.Format(time.RFC3339Nano) + "#" + ulid.Make().String(), Kind: req.Kind, To: req.To, By: req.By, Reason: req.Reason, At: now}
	if hasOld {
		from := Pointer{RecipeVersion: old.RecipeVersion, ModelVersion: old.Champion.Version}
		rec.From = &from
	}
	if rec.BackupKey, err = s.writeBackup(ctx, req, old, hasOld, now); err != nil {
		return MoveRecord{}, err
	}
	if err := s.swapLive(ctx, req.RecipeID, next, old, hasOld); err != nil {
		return MoveRecord{}, err
	}
	var after []error
	if err := s.putNew(ctx, RecipePrefix+req.RecipeID, rec.SK, rec); err != nil {
		after = append(after, fmt.Errorf("record the move: %w", err))
	}
	if err := s.writeReadCopy(ctx, old.Champion, next.Champion); err != nil {
		after = append(after, err)
	}
	s.runPostMove(ctx, req.RecipeID, rec)
	if len(after) > 0 {
		return rec, fmt.Errorf("%w: %w", ErrFollowUp, errors.Join(after...))
	}
	return rec, nil
}

// PostMoveHook follows a move that is already stored: a registry or endpoint sync. LIVE is the truth, so a failed
// hook never undoes the move; it is logged and the next check repairs it.
type PostMoveHook func(ctx context.Context, recipeID string, rec MoveRecord) error

func (s *Store) runPostMove(ctx context.Context, recipeID string, rec MoveRecord) {
	for _, h := range s.PostMoveHooks {
		if err := h(ctx, recipeID, rec); err != nil {
			slog.WarnContext(ctx, "a hook after the move failed; the next check repairs it", "recipe", recipeID, "move", rec.SK, "error", err.Error())
		}
	}
}

func (s *Store) readLive(ctx context.Context, recipeID string) (Live, bool, error) {
	l, err := s.GetLive(ctx, recipeID)
	if errors.Is(err, ErrNotFound) {
		return Live{}, false, nil
	}
	return l, err == nil, err
}

func (s *Store) planMove(ctx context.Context, req MoveRequest, old Live, hasOld bool) (Live, error) {
	if !slices.Contains(MoveKinds, req.Kind) {
		return Live{}, fmt.Errorf("%w: kind %q", ErrBadMove, req.Kind)
	}
	if reason := moveShape(req, old, hasOld); reason != "" {
		return Live{}, fmt.Errorf("%w: %s", ErrBadMove, reason)
	}
	if _, err := s.GetVersion(ctx, req.RecipeID, req.To.RecipeVersion); err != nil {
		return Live{}, fmt.Errorf("%w: recipe version %d: %w", ErrBadMove, req.To.RecipeVersion, err)
	}
	next := Live{RecipeVersion: req.To.RecipeVersion, AcceptedBy: req.By, AcceptedAt: s.Now().UTC(), ArmSalt: old.ArmSalt}
	if next.ArmSalt == "" {
		next.ArmSalt = "secret"
	}
	if req.To.ModelVersion == 0 {
		return next, nil
	}
	m, err := s.GetModel(ctx, req.RecipeID, req.To.ModelVersion)
	if err != nil {
		return Live{}, fmt.Errorf("%w: model version %d: %w", ErrBadMove, req.To.ModelVersion, err)
	}
	if req.Kind == MoveAutoPromote && (m.RecipeVersion != req.To.RecipeVersion || !m.Passed) {
		return Live{}, fmt.Errorf("%w: an auto-promotion takes a passed model of the live recipe version", ErrBadMove)
	}
	next.Champion = ModelRef{Version: m.Version, Ref: m.Ref, Path: m.Path}
	return next, nil
}

func moveShape(req MoveRequest, old Live, hasOld bool) string {
	switch req.Kind {
	case MoveAutoPromote:
		if !hasOld || req.To.RecipeVersion != old.RecipeVersion || req.To.ModelVersion <= old.Champion.Version {
			return "an auto-promotion keeps the recipe version and takes a newer model"
		}
	case MoveRollback:
		retired := old.Champion.Version == 0 && req.To.ModelVersion > 0
		if !hasOld || (!retired && req.To.RecipeVersion >= old.RecipeVersion && req.To.ModelVersion >= old.Champion.Version) {
			return "a rollback goes back to an earlier recipe version or model"
		}
	case MoveRetire:
		if !hasOld || req.To.ModelVersion != 0 {
			return "a retire takes the champion off a live recipe"
		}
	}
	if strings.TrimSpace(req.By) == "" {
		return "a move names who made it"
	}
	return ""
}

func (s *Store) writeBackup(ctx context.Context, req MoveRequest, old Live, hasOld bool, now time.Time) (string, error) {
	b := backup{RecipeID: req.RecipeID, At: now.Format(time.RFC3339Nano)}
	if hasOld {
		b.Live = &old
		if old.RecipeVersion != req.To.RecipeVersion {
			v, err := s.GetVersion(ctx, req.RecipeID, old.RecipeVersion)
			if err != nil {
				return "", err
			}
			b.Version = &v
		}
	}
	body, err := json.Marshal(b)
	if err != nil {
		return "", fmt.Errorf("encode the backup of %s: %w", req.RecipeID, err)
	}
	k := fmt.Sprintf("recipes/%s/backup/%s.json", req.RecipeID, now.Format("20060102T150405.000000000Z"))
	if _, err := s.objects.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(s.bucket), Key: aws.String(k), Body: bytes.NewReader(body),
		ContentType: aws.String("application/json")}); err != nil {
		return "", fmt.Errorf("write the backup of %s: %w", req.RecipeID, err)
	}
	return k, nil
}

func (s *Store) swapLive(ctx context.Context, recipeID string, next, old Live, hasOld bool) error {
	item, err := attributevalue.MarshalMap(next)
	if err != nil {
		return fmt.Errorf("encode the live pointer of %s: %w", recipeID, err)
	}
	item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: RecipePrefix + recipeID}, &types.AttributeValueMemberS{Value: LiveKey}
	in := &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(sk)")}
	if hasOld {
		in.ConditionExpression = aws.String("recipeVersion = :rv AND championModel.version = :mv")
		in.ExpressionAttributeValues = map[string]types.AttributeValue{
			":rv": &types.AttributeValueMemberN{Value: fmt.Sprint(old.RecipeVersion)},
			":mv": &types.AttributeValueMemberN{Value: fmt.Sprint(old.Champion.Version)},
		}
	}
	_, err = s.db.PutItem(ctx, in)
	var moved *types.ConditionalCheckFailedException
	if errors.As(err, &moved) {
		return fmt.Errorf("%s: %w", recipeID, ErrMoved)
	}
	if err != nil {
		return fmt.Errorf("move the live pointer of %s: %w", recipeID, err)
	}
	return nil
}

func (s *Store) writeReadCopy(ctx context.Context, old, next ModelRef) error {
	if next.Ref == "" {
		if old.Ref == "" {
			return nil
		}
		_, err := s.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: key(ModelPrefix+old.Ref, ChampionKey)})
		if err != nil {
			return fmt.Errorf("clear the champion copy of %s: %w", old.Ref, err)
		}
		return nil
	}
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table), Key: key(ModelPrefix+next.Ref, ChampionKey),
		UpdateExpression:          aws.String("SET version = :v, recipeCopy = :t"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":v": &types.AttributeValueMemberN{Value: fmt.Sprint(next.Version)}, ":t": &types.AttributeValueMemberBOOL{Value: true}}})
	if err != nil {
		return fmt.Errorf("write the champion copy of %s: %w", next.Ref, err)
	}
	return nil
}

func (s *Store) Moves(ctx context.Context, recipeID string, limit int32) ([]MoveRecord, error) {
	items, err := s.query(ctx, RecipePrefix+recipeID, MovePrefix, false, limit)
	if err != nil {
		return nil, err
	}
	var out []MoveRecord
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

type RemedyResult struct {
	Version int
	Move    *MoveRecord
}

func (s *Store) ApplyRemedy(ctx context.Context, r Recipe, mode, by, reason string) (RemedyResult, error) {
	if mode == "" || mode == RemedyOff {
		return RemedyResult{}, nil
	}
	n, err := s.NextVersion(ctx, r.RecipeID)
	if err != nil {
		return RemedyResult{}, err
	}
	live, hasLive, err := s.readLive(ctx, r.RecipeID)
	if err != nil {
		return RemedyResult{}, err
	}
	if err := s.PutVersion(ctx, r, Version{Version: n, MadeBy: by, MadeHow: "remedy", From: live.RecipeVersion}); err != nil {
		return RemedyResult{}, err
	}
	if mode != RemedyAuto || !hasLive {
		return RemedyResult{Version: n}, nil
	}
	rec, err := s.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{RecipeVersion: n, ModelVersion: live.Champion.Version}, By: by, Reason: reason})
	return RemedyResult{Version: n, Move: &rec}, err
}

// EndpointsAfterMove is the post-move hook that asks the endpoints function to follow a move, without waiting for it:
// LIVE is written first, and the endpoint catches up. No function name gives a hook that does nothing.
func EndpointsAfterMove(inv Invoker, function string) PostMoveHook {
	return func(ctx context.Context, recipeID string, rec MoveRecord) error {
		if function == "" || inv == nil {
			return nil
		}
		body, err := json.Marshal(map[string]string{"recipeId": recipeID, "move": rec.SK})
		if err != nil {
			return err
		}
		_, err = inv.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(function), InvocationType: lambdatypes.InvocationTypeEvent, Payload: body})
		return err
	}
}
