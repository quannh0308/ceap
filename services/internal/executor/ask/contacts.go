package ask

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/store"
)

const (
	contactsSQL = `SELECT g.subject, max(CAST(c.%[3]s AS varchar)) FROM %[1]s g JOIN %[2]s c ON CAST(c.%[4]s AS varchar) = g.subject ` +
		`WHERE g.program = ? AND g.run_day = CAST(? AS DATE) AND g.run_id = ? AND g.eligible GROUP BY g.subject`
	personalSQL = `SELECT g.subject, max(p.value) FROM %[1]s g JOIN %[2]s c ON CAST(c.%[4]s AS varchar) = g.subject ` +
		`JOIN %[5]s p ON p.hash = c.%[3]s AND p.column_name = '%[6]s' ` +
		`WHERE g.program = ? AND g.run_day = CAST(? AS DATE) AND g.run_id = ? AND g.eligible GROUP BY g.subject`
)

var (
	ErrBadContacts  = errors.New("bad contact source")
	datasetPattern  = regexp.MustCompile(dataset.IDRule)
	refPattern      = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)
	runDayPattern   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	errContactsRows = errors.New("a contact row does not have two fields")
)

type QueryRunner interface {
	QueryRows(ctx context.Context, sql string, params []string) ([][]string, error)
}

// AthenaContacts reads one contact per subject. With Raw set, a hashed address column is read back as raw values
// from the Personal catalog, which only the send role may read; without it, the hash itself is the contact key.
type AthenaContacts struct {
	Rows     QueryRunner
	Catalog  string
	Personal string
	Raw      bool
}

func (c *AthenaContacts) buildQuery(run store.Run, src store.Contacts) (sql string, params []string, err error) {
	ok := datasetPattern.MatchString(src.Dataset) && columnPattern.MatchString(src.Key) && columnPattern.MatchString(src.Address) &&
		refPattern.MatchString(run.RunID) && refPattern.MatchString(run.ProgramID) && runDayPattern.MatchString(run.RunDay)
	if !ok {
		return "", nil, fmt.Errorf("contacts %+v for run %s: %w", src, run.RunID, ErrBadContacts)
	}
	gaps := `"` + c.Catalog + `"."ceap"."gaps"`
	table := `"` + c.Catalog + `"."ceap"."ds_` + src.Dataset + `"`
	params = []string{"'" + run.ProgramID + "'", "'" + run.RunDay + "'", "'" + run.RunID + "'"}
	raw, hashed := strings.CutSuffix(src.Address, dataset.HashSuffix)
	if !hashed || !c.Raw {
		return fmt.Sprintf(contactsSQL, gaps, table, src.Address, src.Key), params, nil
	}
	if c.Personal == "" {
		return "", nil, fmt.Errorf("contacts %+v for run %s: a hashed contact column needs the personal store: %w", src, run.RunID, ErrBadContacts)
	}
	personal := `"` + c.Personal + `"."ceap"."ds_` + src.Dataset + `"`
	return fmt.Sprintf(personalSQL, gaps, table, src.Address, src.Key, personal, raw), params, nil
}

func (c *AthenaContacts) ReadAddresses(ctx context.Context, run store.Run, src store.Contacts) (map[string]string, error) {
	sql, params, err := c.buildQuery(run, src)
	if err != nil {
		return nil, err
	}
	rows, err := c.Rows.QueryRows(ctx, sql, params)
	if err != nil {
		return nil, fmt.Errorf("read contacts of run %s: %w", run.RunID, err)
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		if len(row) != 2 {
			return nil, fmt.Errorf("read contacts of run %s: %w", run.RunID, errContactsRows)
		}
		if row[1] != "" {
			out[row[0]] = row[1]
		}
	}
	return out, nil
}
