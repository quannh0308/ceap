package ask

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	contactsSQL = `SELECT g.subject, max(CAST(c.%[3]s AS varchar)) FROM %[1]s g JOIN %[2]s c ON CAST(c.%[4]s AS varchar) = g.subject ` +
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

// PersonalValues turns hashes of one personal column back into raw values, reading only that dataset's personal table.
type PersonalValues interface {
	ReadValues(ctx context.Context, dataset, column string, hashes []string) (map[string]string, error)
}

// AthenaContacts reads one contact per subject. With Raw set, a hashed address column is read back as raw values
// through Personal, in a second query with credentials for that one dataset; without it, the hash is the contact key.
type AthenaContacts struct {
	Rows     QueryRunner
	Catalog  string
	Personal PersonalValues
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
	if strings.HasSuffix(src.Address, dataset.HashSuffix) && c.Raw && c.Personal == nil {
		return "", nil, fmt.Errorf("contacts %+v for run %s: a hashed contact column needs the personal store: %w", src, run.RunID, ErrBadContacts)
	}
	return fmt.Sprintf(contactsSQL, gaps, table, src.Address, src.Key), params, nil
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
	raw, hashed := strings.CutSuffix(src.Address, dataset.HashSuffix)
	if !hashed || !c.Raw {
		return out, nil
	}
	return c.readRaw(ctx, run, src.Dataset, raw, out)
}

func (c *AthenaContacts) readRaw(ctx context.Context, run store.Run, datasetID, column string, hashes map[string]string) (map[string]string, error) {
	unique := make([]string, 0, len(hashes))
	seen := map[string]bool{}
	for _, h := range hashes {
		if !seen[h] {
			seen[h] = true
			unique = append(unique, h)
		}
	}
	values, err := c.Personal.ReadValues(ctx, datasetID, column, unique)
	if err != nil {
		return nil, fmt.Errorf("read raw contacts of run %s: %w", run.RunID, err)
	}
	out := make(map[string]string, len(hashes))
	for subject, h := range hashes {
		if v := values[h]; v != "" {
			out[subject] = v
		}
	}
	return out, nil
}
