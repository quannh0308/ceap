package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var (
	ErrAppInstalled    = errors.New("app is already installed")
	ErrAppNotInstalled = errors.New("app is not installed")
)

type AppAPI interface {
	DynamoAPI
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

type AppVersion struct {
	AppID        string    `dynamodbav:"appId"`
	Registry     int       `dynamodbav:"registryVersion"`
	Version      string    `dynamodbav:"version"`
	Hash         string    `dynamodbav:"hash"`
	ManifestYAML string    `dynamodbav:"manifestYaml"`
	RecordedAt   time.Time `dynamodbav:"recordedAt"`
}

type Install struct {
	AppID       string            `dynamodbav:"appId"`
	Registry    int               `dynamodbav:"registryVersion"`
	Version     string            `dynamodbav:"version"`
	InstalledBy string            `dynamodbav:"installedBy"`
	InstalledAt time.Time         `dynamodbav:"installedAt"`
	Runtime     string            `dynamodbav:"runtime,omitempty"`
	Target      string            `dynamodbav:"target,omitempty"`
	StackName   string            `dynamodbav:"stackName,omitempty"`
	StackStatus string            `dynamodbav:"stackStatus,omitempty"`
	Config      map[string]string `dynamodbav:"config,omitempty"`
	SecretsSet  []string          `dynamodbav:"secretsSet,omitempty"`
	Disabled    bool              `dynamodbav:"disabled,omitempty"`
	Status      string            `dynamodbav:"status,omitempty"`
	FailedStep  string            `dynamodbav:"failedStep,omitempty"`
	Reason      string            `dynamodbav:"reason,omitempty"`
	ByDefault   bool              `dynamodbav:"-"`
}

type Apps struct {
	client AppAPI
	table  string
	stage  string
}

func NewApps(client AppAPI, table, stage string) *Apps {
	return &Apps{client: client, table: table, stage: stage}
}

func AppKey(id string) string { return "APP#" + id }

func InstallKey(stage string) string { return "INSTALL#" + stage }

func HashManifest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *Apps) RecordAppVersion(ctx context.Context, v AppVersion) (int, error) {
	latest, found, err := s.readLatestAppVersion(ctx, v.AppID)
	if err != nil {
		return 0, err
	}
	if found && latest.Hash == v.Hash {
		return latest.Registry, nil
	}
	v.Registry = latest.Registry + 1
	item, err := attributevalue.MarshalMap(v)
	if err != nil {
		return 0, fmt.Errorf("encode app %s: %w", v.AppID, err)
	}
	item["pk"] = &types.AttributeValueMemberS{Value: AppKey(v.AppID)}
	item["sk"] = &types.AttributeValueMemberS{Value: VersionKey(v.Registry)}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)"),
	})
	if err != nil {
		return 0, fmt.Errorf("record app %s version %d: %w", v.AppID, v.Registry, err)
	}
	return v.Registry, nil
}

func (s *Apps) readLatestAppVersion(ctx context.Context, id string) (AppVersion, bool, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :v)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: AppKey(id)}, ":v": &types.AttributeValueMemberS{Value: "VERSION#"},
		},
		ScanIndexForward: aws.Bool(false), Limit: aws.Int32(1),
	})
	if err != nil {
		return AppVersion{}, false, fmt.Errorf("read app %s versions: %w", id, err)
	}
	if len(out.Items) == 0 {
		return AppVersion{}, false, nil
	}
	var v AppVersion
	if err := attributevalue.UnmarshalMap(out.Items[0], &v); err != nil {
		return AppVersion{}, false, fmt.Errorf("decode app %s version: %w", id, err)
	}
	return v, true, nil
}

func (s *Apps) PutInstall(ctx context.Context, in Install) error {
	item, err := attributevalue.MarshalMap(in)
	if err != nil {
		return fmt.Errorf("encode install %s: %w", in.AppID, err)
	}
	item["pk"] = &types.AttributeValueMemberS{Value: InstallKey(s.stage)}
	item["sk"] = &types.AttributeValueMemberS{Value: AppKey(in.AppID)}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk) OR disabled = :t OR #st = :failed"),
		ExpressionAttributeNames:  map[string]string{"#st": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":t": &types.AttributeValueMemberBOOL{Value: true}, ":failed": &types.AttributeValueMemberS{Value: "failed"}},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return fmt.Errorf("install %s: %w", in.AppID, ErrAppInstalled)
	}
	if err != nil {
		return fmt.Errorf("install %s: %w", in.AppID, err)
	}
	return nil
}

func (s *Apps) DisableInstall(ctx context.Context, in Install) error {
	in.Disabled = true
	item, err := attributevalue.MarshalMap(in)
	if err != nil {
		return fmt.Errorf("encode disabled install %s: %w", in.AppID, err)
	}
	item["pk"] = &types.AttributeValueMemberS{Value: InstallKey(s.stage)}
	item["sk"] = &types.AttributeValueMemberS{Value: AppKey(in.AppID)}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("disable %s: %w", in.AppID, err)
	}
	return nil
}

func (s *Apps) DeleteInstall(ctx context.Context, appID string) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(s.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: InstallKey(s.stage)}, "sk": &types.AttributeValueMemberS{Value: AppKey(appID)},
		},
		ConditionExpression: aws.String("attribute_exists(pk)"),
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return fmt.Errorf("uninstall %s: %w", appID, ErrAppNotInstalled)
	}
	if err != nil {
		return fmt.Errorf("uninstall %s: %w", appID, err)
	}
	return nil
}

func (s *Apps) ForgetInstall(ctx context.Context, appID string) error {
	if _, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: s.installKey(appID)}); err != nil {
		return fmt.Errorf("forget install %s: %w", appID, err)
	}
	return nil
}

func (s *Apps) MarkInstall(ctx context.Context, appID, status, failedStep, reason string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.installKey(appID),
		UpdateExpression:         aws.String("SET appId = :a, #st = :s, failedStep = :f, reason = :r"),
		ExpressionAttributeNames: map[string]string{"#st": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":a": &types.AttributeValueMemberS{Value: appID}, ":s": &types.AttributeValueMemberS{Value: status},
			":f": &types.AttributeValueMemberS{Value: failedStep}, ":r": &types.AttributeValueMemberS{Value: reason},
		},
	})
	if err != nil {
		return fmt.Errorf("mark install %s %s: %w", appID, status, err)
	}
	return nil
}

func (s *Apps) MarkInstalled(ctx context.Context, appID, stackStatus string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.installKey(appID),
		UpdateExpression:         aws.String("SET appId = :a, #st = :s, stackStatus = :ss, failedStep = :e, reason = :e"),
		ExpressionAttributeNames: map[string]string{"#st": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":a": &types.AttributeValueMemberS{Value: appID}, ":s": &types.AttributeValueMemberS{Value: "installed"},
			":ss": &types.AttributeValueMemberS{Value: stackStatus}, ":e": &types.AttributeValueMemberS{Value: ""},
		},
	})
	if err != nil {
		return fmt.Errorf("mark install %s installed: %w", appID, err)
	}
	return nil
}

func (s *Apps) installKey(appID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: InstallKey(s.stage)}, "sk": &types.AttributeValueMemberS{Value: AppKey(appID)},
	}
}

func (s *Apps) ListInstalls(ctx context.Context) ([]Install, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :app)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: InstallKey(s.stage)}, ":app": &types.AttributeValueMemberS{Value: "APP#"},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("list installs: %w", err)
	}
	installs := make([]Install, 0, len(out.Items))
	for _, raw := range out.Items {
		var in Install
		if err := attributevalue.UnmarshalMap(raw, &in); err != nil {
			return nil, fmt.Errorf("decode install: %w", err)
		}
		installs = append(installs, in)
	}
	return installs, nil
}

func (s *Apps) SetInstallConfig(ctx context.Context, appID string, values map[string]string, secretsSet []string) error {
	config, err := attributevalue.Marshal(values)
	if err != nil {
		return fmt.Errorf("encode config of %s: %w", appID, err)
	}
	set, err := attributevalue.Marshal(secretsSet)
	if err != nil {
		return fmt.Errorf("encode config of %s: %w", appID, err)
	}
	_, err = s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: InstallKey(s.stage)}, "sk": &types.AttributeValueMemberS{Value: AppKey(appID)},
		},
		UpdateExpression:          aws.String("SET config = :c, secretsSet = :s"),
		ConditionExpression:       aws.String("attribute_exists(pk)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":c": config, ":s": set},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return fmt.Errorf("configure %s: %w", appID, ErrAppNotInstalled)
	}
	if err != nil {
		return fmt.Errorf("configure %s: %w", appID, err)
	}
	return nil
}
