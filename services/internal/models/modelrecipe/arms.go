package modelrecipe

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

const (
	armScale     = 10_000
	SecretBytes  = 32
	ArmTreated   = string(chooser.ArmTreated)
	ArmHoldout   = string(chooser.ArmHoldout)
	armSecretFmt = "ceap/%s/recipe-arms/%s"
)

type SecretAPI interface {
	CreateSecret(ctx context.Context, in *secretsmanager.CreateSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error)
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

type ArmSecrets struct {
	client SecretAPI
	stage  string
	random func([]byte) (int, error)
}

func NewArmSecrets(client SecretAPI, stage string) *ArmSecrets {
	return &ArmSecrets{client: client, stage: stage, random: rand.Read}
}

func ArmSecretName(stage, recipeID string) string { return fmt.Sprintf(armSecretFmt, stage, recipeID) }

func (a *ArmSecrets) Ensure(ctx context.Context, recipeID string) error {
	buf := make([]byte, SecretBytes)
	if _, err := a.random(buf); err != nil {
		return fmt.Errorf("draw the arm secret of %s: %w", recipeID, err)
	}
	_, err := a.client.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: aws.String(ArmSecretName(a.stage, recipeID)),
		SecretString: aws.String(base64.StdEncoding.EncodeToString(buf)), Description: aws.String("salts the person arms of one model recipe")})
	var exists *smtypes.ResourceExistsException
	if err != nil && !errors.As(err, &exists) {
		return fmt.Errorf("store the arm secret of %s: %w", recipeID, err)
	}
	return nil
}

func (a *ArmSecrets) Read(ctx context.Context, recipeID string) ([]byte, error) {
	out, err := a.client.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(ArmSecretName(a.stage, recipeID))})
	if err != nil {
		return nil, fmt.Errorf("read the arm secret of %s: %w", recipeID, err)
	}
	secret, err := base64.StdEncoding.DecodeString(aws.ToString(out.SecretString))
	if err != nil || len(secret) != SecretBytes {
		return nil, fmt.Errorf("the arm secret of %s is not %d bytes", recipeID, SecretBytes)
	}
	return secret, nil
}

func SaltedArm(secret []byte, unitKey string, holdout float64) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(unitKey))
	bucket := binary.BigEndian.Uint64(mac.Sum(nil)[:8]) % armScale
	if bucket < uint64(math.Round(holdout*armScale)) {
		return ArmHoldout
	}
	return ArmTreated
}

type Pair struct {
	Treated string `json:"treated"`
	Held    string `json:"held"`
}

type Pick struct {
	UnitKey string  `json:"unitKey"`
	Score   float64 `json:"score"`
	Rank    int     `json:"rank"`
	Reason  string  `json:"reason,omitempty"`
	Zone    string  `json:"zone,omitempty"`
	Day     string  `json:"day,omitempty"`
	Hour    int     `json:"hour,omitempty"`
}

type ListRow struct {
	UnitKey string  `json:"unitKey"`
	Arm     string  `json:"arm"`
	Score   float64 `json:"score"`
	Rank    int     `json:"rank,omitempty"`
	Reason  string  `json:"reason,omitempty"`
}

var ErrNoTwin = errors.New("a picked zone has no held twin")

func ArmRows(r Recipe, picks []Pick, pairs []Pair, secret []byte) ([]ListRow, error) {
	switch r.Arms.Kind {
	case ArmsPairs:
		return pairRows(picks, pairs)
	case ArmsProgram:
		return keyedRows(picks, func(k string) string { return string(AssignProgramArm(r, k)) }), nil
	case ArmsSalted:
		if len(secret) != SecretBytes {
			return nil, errors.New("salted arms need the recipe's arm secret")
		}
		return keyedRows(picks, func(k string) string { return SaltedArm(secret, k, r.Arms.Holdout) }), nil
	}
	return nil, fmt.Errorf("arms kind %q is not pairs, salted or program", r.Arms.Kind)
}

func keyedRows(picks []Pick, arm func(string) string) []ListRow {
	out := make([]ListRow, 0, len(picks))
	for _, p := range picks {
		row := ListRow{UnitKey: p.UnitKey, Arm: arm(p.UnitKey), Score: p.Score, Rank: p.Rank, Reason: p.Reason}
		if row.Arm == ArmHoldout {
			row.Rank = 0
		}
		out = append(out, row)
	}
	return out
}

func pairRows(picks []Pick, pairs []Pair) ([]ListRow, error) {
	twin := make(map[string]string, len(pairs))
	for _, p := range pairs {
		twin[p.Treated] = p.Held
	}
	out := make([]ListRow, 0, 2*len(picks))
	for _, p := range picks {
		held, ok := twin[p.Zone]
		if !ok {
			return nil, fmt.Errorf("%w: zone %s", ErrNoTwin, p.Zone)
		}
		out = append(out, ListRow{UnitKey: p.UnitKey, Arm: ArmTreated, Score: p.Score, Rank: p.Rank, Reason: p.Reason},
			ListRow{UnitKey: fmt.Sprintf("%s#%s#%d", held, p.Day, p.Hour), Arm: ArmHoldout})
	}
	return out, nil
}
