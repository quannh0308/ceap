package built

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

const (
	namespace = "ceap"
	maxTables = 1000
)

// Doer sends one HTTP request.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// S3Tables calls S3 Tables ListTables on the REST API, signed with SigV4, in the ceap namespace.
type S3Tables struct {
	HTTP        Doer
	Credentials aws.CredentialsProvider
	Region      string
	Now         func() time.Time
}

type listTablesPage struct {
	Tables []struct {
		Name string `json:"name"`
	} `json:"tables"`
	ContinuationToken string `json:"continuationToken"`
}

// ListTables lists every table name of the bucket, page by page.
func (c *S3Tables) ListTables(ctx context.Context, bucketARN string) ([]string, error) {
	var names []string
	token := ""
	for {
		page, err := c.listPage(ctx, bucketARN, token)
		if err != nil {
			return nil, err
		}
		for _, t := range page.Tables {
			names = append(names, t.Name)
		}
		if page.ContinuationToken == "" {
			return names, nil
		}
		token = page.ContinuationToken
	}
}

func (c *S3Tables) listPage(ctx context.Context, bucketARN, token string) (listTablesPage, error) {
	q := url.Values{"namespace": {namespace}, "maxTables": {strconv.Itoa(maxTables)}}
	if token != "" {
		q.Set("continuationToken", token)
	}
	escaped := "/tables/" + url.PathEscape(bucketARN)
	u := &url.URL{Scheme: "https", Host: "s3tables." + c.Region + ".amazonaws.com", Path: "/tables/" + bucketARN, RawPath: escaped, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return listTablesPage{}, err
	}
	creds, err := c.Credentials.Retrieve(ctx)
	if err != nil {
		return listTablesPage{}, fmt.Errorf("read credentials: %w", err)
	}
	empty := sha256.Sum256(nil)
	if err := v4.NewSigner().SignHTTP(ctx, creds, req, hex.EncodeToString(empty[:]), "s3tables", c.Region, c.Now()); err != nil {
		return listTablesPage{}, fmt.Errorf("sign list tables: %w", err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return listTablesPage{}, fmt.Errorf("list the tables of %s: %w", bucketARN, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return listTablesPage{}, err
	}
	if resp.StatusCode >= 300 {
		return listTablesPage{}, fmt.Errorf("list the tables of %s: status %d: %s", bucketARN, resp.StatusCode, raw[:min(len(raw), 300)])
	}
	var page listTablesPage
	err = json.Unmarshal(raw, &page)
	return page, err
}

// AthenaSizes reads current files from "<table>$files" and retained snapshots from "<table>$snapshots", in one query.
type AthenaSizes struct {
	Runner    athenarun.Runner
	Workgroup string
	Catalog   string
}

// Sizes reads the sizes of the tables; no tables reads nothing.
func (a AthenaSizes) Sizes(ctx context.Context, tables []string) (map[string]Size, error) {
	out := map[string]Size{}
	if len(tables) == 0 {
		return out, nil
	}
	sql, err := SizeSQL(tables)
	if err != nil {
		return nil, err
	}
	res, err := a.Runner.Run(ctx, athenarun.Query{SQL: sql, Workgroup: a.Workgroup, Catalog: a.Catalog, Database: namespace})
	if err != nil {
		return nil, fmt.Errorf("read the table sizes: %w", err)
	}
	return ParseSizes(athenarun.Strings(res.Rows))
}

// SizeSQL is one UNION ALL over the tables' $files (current bytes) and $snapshots (bytes every retained snapshot
// holds: the oldest snapshot's files plus the files each later one added).
func SizeSQL(tables []string) (string, error) {
	parts := make([]string, 0, 2*len(tables))
	const added = `try_cast(element_at(summary, 'added-files-size') AS bigint)`
	const total = `try_cast(element_at(summary, 'total-files-size') AS bigint)`
	for _, t := range tables {
		if !safeName.MatchString(t) {
			return "", fmt.Errorf("table name %q is not a CEAP name", t)
		}
		parts = append(parts,
			fmt.Sprintf(`SELECT '%[1]s' t, 'files' k, count(*) n, coalesce(sum(file_size_in_bytes), 0) b FROM "%[1]s$files"`, t),
			fmt.Sprintf(`SELECT '%[1]s' t, 'snapshots' k, count(*) n, coalesce(sum(%[2]s), 0) + coalesce(min_by(%[3]s - %[2]s, committed_at), 0) b FROM "%[1]s$snapshots"`, t, added, total))
	}
	return strings.Join(parts, " UNION ALL "), nil
}

// ParseSizes reads rows of table, kind, count and bytes; retained is what the snapshots hold beyond the current files.
func ParseSizes(rows [][]string) (map[string]Size, error) {
	out := map[string]Size{}
	held := map[string]int64{}
	for _, r := range rows {
		if len(r) != 4 {
			return nil, fmt.Errorf("size row %v has %d columns", r, len(r))
		}
		n, errN := strconv.ParseInt(r[2], 10, 64)
		b, errB := strconv.ParseInt(r[3], 10, 64)
		if errN != nil || errB != nil {
			return nil, fmt.Errorf("size row %v is not numbers", r)
		}
		z := out[r[0]]
		if r[1] == "files" {
			z.Files, z.Bytes = n, b
		} else {
			held[r[0]] = b
		}
		out[r[0]] = z
	}
	for t, b := range held {
		z := out[t]
		z.Retained = max(0, b-z.Bytes)
		out[t] = z
	}
	return out, nil
}

// ListObjectsAPI is the S3 call the landing sizer makes.
type ListObjectsAPI interface {
	ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
}

// S3Prefixes sums object sizes under prefixes of the landing bucket.
type S3Prefixes struct {
	Client ListObjectsAPI
	Bucket string
}

// PrefixBytes sums the sizes of every object under the prefix.
func (p S3Prefixes) PrefixBytes(ctx context.Context, prefix string) (int64, error) {
	var sum int64
	pages := s3.NewListObjectsV2Paginator(p.Client, &s3.ListObjectsV2Input{Bucket: aws.String(p.Bucket), Prefix: aws.String(prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return 0, fmt.Errorf("list %s: %w", prefix, err)
		}
		for _, o := range page.Contents {
			sum += aws.ToInt64(o.Size)
		}
	}
	return sum, nil
}
