package ask

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	ststypes "github.com/aws/aws-sdk-go-v2/service/sts/types"
)

const (
	PersonalReadTag       = "dataset"
	PersonalResultsPrefix = "athena-personal/"
	personalSessionTime   = 15 * time.Minute
	personalHashesPerSQL  = 500
	personalValuesSQL     = `SELECT hash, max(value) FROM "%s"."ceap"."ds_%s" WHERE column_name = '%s' AND hash IN (%s) GROUP BY hash`
)

var (
	ErrBadPersonalRead = errors.New("bad personal read")
	hashPattern        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

type STSAPI interface {
	AssumeRole(ctx context.Context, in *sts.AssumeRoleInput, opts ...func(*sts.Options)) (*sts.AssumeRoleOutput, error)
}

// TaggedPersonal reads one dataset's personal table with a session of RoleARN tagged dataset=<id>. The role's policy
// allows only the table ds_<tag>, so this code cannot reach another dataset's table even by building another name.
type TaggedPersonal struct {
	STS     STSAPI
	RoleARN string
	Catalog string
	Runner  func(creds aws.CredentialsProvider, datasetID string) QueryRunner
}

func (p *TaggedPersonal) ReadValues(ctx context.Context, datasetID, column string, hashes []string) (map[string]string, error) {
	badHash := slices.ContainsFunc(hashes, func(h string) bool { return !hashPattern.MatchString(h) })
	if !datasetPattern.MatchString(datasetID) || !columnPattern.MatchString(column) || badHash {
		return nil, fmt.Errorf("personal values of %s.%s: %w", datasetID, column, ErrBadPersonalRead)
	}
	out := map[string]string{}
	if len(hashes) == 0 {
		return out, nil
	}
	creds, err := p.assume(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	rows := p.Runner(creds, datasetID)
	for chunk := range slices.Chunk(hashes, personalHashesPerSQL) {
		sql := fmt.Sprintf(personalValuesSQL, p.Catalog, datasetID, column, "'"+strings.Join(chunk, "', '")+"'")
		got, err := rows.QueryRows(ctx, sql, nil)
		if err != nil {
			return nil, fmt.Errorf("personal values of %s.%s: %w", datasetID, column, err)
		}
		for _, row := range got {
			if len(row) != 2 {
				return nil, fmt.Errorf("personal values of %s.%s: %w", datasetID, column, errContactsRows)
			}
			out[row[0]] = row[1]
		}
	}
	return out, nil
}

func (p *TaggedPersonal) assume(ctx context.Context, datasetID string) (aws.CredentialsProvider, error) {
	out, err := p.STS.AssumeRole(ctx, &sts.AssumeRoleInput{
		RoleArn:         aws.String(p.RoleARN),
		RoleSessionName: aws.String(personalSessionName(datasetID)),
		Tags:            []ststypes.Tag{{Key: aws.String(PersonalReadTag), Value: aws.String(datasetID)}},
		DurationSeconds: aws.Int32(int32(personalSessionTime.Seconds())),
	})
	if err != nil {
		return nil, fmt.Errorf("assume the personal read role for %s: %w", datasetID, err)
	}
	c := out.Credentials
	return credentials.NewStaticCredentialsProvider(aws.ToString(c.AccessKeyId), aws.ToString(c.SecretAccessKey), aws.ToString(c.SessionToken)), nil
}

func personalSessionName(datasetID string) string {
	name := "executor-" + datasetID
	return name[:min(len(name), 64)]
}
