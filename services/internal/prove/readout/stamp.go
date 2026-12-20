package readout

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
)

var ReadTables = []string{"outcomes", "actions", "results", "gaps"}

type tableGetter interface {
	GetTable(ctx context.Context, in *glue.GetTableInput, opts ...func(*glue.Options)) (*glue.GetTableOutput, error)
}

type GlueStamper struct {
	Client  tableGetter
	Catalog string
}

func (g GlueStamper) StampTables(ctx context.Context, tables []string) (string, error) {
	stamps := make([]string, len(tables))
	errs := make([]error, len(tables))
	var wg sync.WaitGroup
	for i, name := range tables {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stamps[i], errs[i] = g.stampTable(ctx, name)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return "", err
		}
	}
	return strings.Join(stamps, "|"), nil
}

func (g GlueStamper) stampTable(ctx context.Context, name string) (string, error) {
	out, err := g.Client.GetTable(ctx, &glue.GetTableInput{CatalogId: aws.String(g.Catalog), DatabaseName: aws.String(database), Name: aws.String(name)})
	if err != nil {
		return "", fmt.Errorf("read the commit of table %s: %w", name, err)
	}
	if out.Table == nil {
		return "", fmt.Errorf("read the commit of table %s: no table", name)
	}
	return name + "=" + out.Table.Parameters["metadata_location"] + "@" + aws.ToString(out.Table.VersionId), nil
}
