package readout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/glue/types"
)

type catalogTables map[string]string

func (c catalogTables) GetTable(_ context.Context, in *glue.GetTableInput, _ ...func(*glue.Options)) (*glue.GetTableOutput, error) {
	loc, ok := c[aws.ToString(in.Name)]
	if !ok {
		return nil, errors.New("no such table")
	}
	if aws.ToString(in.CatalogId) != "s3tablescatalog/t" || aws.ToString(in.DatabaseName) != database {
		return nil, errors.New("wrong catalog")
	}
	return &glue.GetTableOutput{Table: &types.Table{Parameters: map[string]string{"metadata_location": loc}, VersionId: aws.String("7")}}, nil
}

func TestStampTablesNamesTheCommitOfEachTable(t *testing.T) {
	g := GlueStamper{Client: catalogTables{"outcomes": "m/00009.json", "actions": "m/00003.json"}, Catalog: "s3tablescatalog/t"}
	got, err := g.StampTables(context.Background(), []string{"outcomes", "actions"})
	if err != nil || got != "outcomes=m/00009.json@7|actions=m/00003.json@7" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := g.StampTables(context.Background(), []string{"outcomes", "gaps"}); err == nil || !strings.Contains(err.Error(), "gaps") {
		t.Fatalf("a missing table must fail: %v", err)
	}
}
