package source

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
)

const (
	csvSampleBytes   = int64(1) << 20
	csvSampleObjects = 10
	minTimeoutMin    = 30
	parquetMagic     = "PAR1"
)

var ErrNotParquet = errors.New("the file is not Parquet")

// Sizing is what the ingest of one version reads and the run sizes that follow from it.
type Sizing struct {
	Rows           int64             `json:"rows"`
	Bytes          int64             `json:"bytes"`
	Objects        int               `json:"objects"`
	RowsFrom       string            `json:"rowsFrom"`
	Ingest         estimate.Estimate `json:"ingest"`
	Profile        estimate.Estimate `json:"profile"`
	IngestMinutes  int               `json:"ingestMinutes"`
	ProfileMinutes int               `json:"profileMinutes"`
}

// Rates are the stage's measured rows per worker-second for each read the ingest workflow sizes.
type Rates struct {
	Parquet     float64 `json:"parquet"`
	CSV         float64 `json:"csv"`
	Table       float64 `json:"table"`
	TargetHours float64 `json:"targetHours"`
	MaxWorkers  int     `json:"maxWorkers"`
}

// TimeoutMinutes is twice the estimated hours, at least 30 minutes: a run that takes twice its estimate is stopped.
func TimeoutMinutes(e estimate.Estimate) int {
	return max(minTimeoutMin, int(math.Ceil(e.Hours*2*60)))
}

// SizeVersion counts the rows under a landing prefix, from Parquet footers or from CSV bytes over a sampled row
// size, and sizes the ingest and profile runs from them.
func SizeVersion(ctx context.Context, objects ObjectReader, landing, prefix, format string, r Rates) (Sizing, error) {
	keys, sizes, err := listLanded(ctx, objects, landing, prefix)
	if err != nil {
		return Sizing{}, err
	}
	out := Sizing{Objects: len(keys)}
	for _, n := range sizes {
		out.Bytes += n
	}
	rate := r.CSV
	if format == "parquet" {
		rate, out.RowsFrom = r.Parquet, "parquet footers"
		for i, key := range keys {
			n, err := readFooterRows(ctx, objects, landing, key, sizes[i])
			if err != nil {
				return Sizing{}, err
			}
			out.Rows += n
		}
	} else {
		out.RowsFrom = fmt.Sprintf("bytes over the row size of the first MB of %d files", min(len(keys), csvSampleObjects))
		if out.Rows, err = countCSVRows(ctx, objects, landing, keys, out.Bytes); err != nil {
			return Sizing{}, err
		}
	}
	out.Ingest = estimate.Glue(out.Rows, estimate.Rates{RowsPerWorkerSecond: rate, TargetHours: r.TargetHours, MaxWorkers: r.MaxWorkers})
	out.Profile = estimate.Glue(out.Rows, estimate.Rates{RowsPerWorkerSecond: r.Table, TargetHours: r.TargetHours, MaxWorkers: r.MaxWorkers})
	out.IngestMinutes, out.ProfileMinutes = TimeoutMinutes(out.Ingest), TimeoutMinutes(out.Profile)
	return out, nil
}

func listLanded(ctx context.Context, objects ObjectReader, landing, prefix string) (keys []string, sizes []int64, err error) {
	in := &s3.ListObjectsV2Input{Bucket: aws.String(landing), Prefix: aws.String(prefix)}
	for {
		page, lerr := objects.ListObjectsV2(ctx, in)
		if lerr != nil {
			return nil, nil, fmt.Errorf("list %s: %w", prefix, lerr)
		}
		for _, o := range page.Contents {
			if k := aws.ToString(o.Key); !strings.HasSuffix(k, "/") {
				keys, sizes = append(keys, k), append(sizes, aws.ToInt64(o.Size))
			}
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		in.ContinuationToken = page.NextContinuationToken
	}
	if len(keys) == 0 {
		return nil, nil, fmt.Errorf("%w under %s", ErrNoObjects, prefix)
	}
	return keys, sizes, nil
}

func readRange(ctx context.Context, objects ObjectReader, landing, key, rng string) ([]byte, error) {
	got, err := objects.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(landing), Key: aws.String(key), Range: aws.String(rng)})
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", key, rng, err)
	}
	defer got.Body.Close()
	body, err := io.ReadAll(got.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", key, rng, err)
	}
	return body, nil
}

func readFooterRows(ctx context.Context, objects ObjectReader, landing, key string, size int64) (int64, error) {
	tail, err := readRange(ctx, objects, landing, key, "bytes=-8")
	if err != nil {
		return 0, err
	}
	if len(tail) != 8 || string(tail[4:]) != parquetMagic {
		return 0, fmt.Errorf("%w: %s", ErrNotParquet, key)
	}
	n := int64(binary.LittleEndian.Uint32(tail[:4]))
	if n <= 0 || n+8 > size {
		return 0, fmt.Errorf("%w: %s has a footer of %d bytes", ErrNotParquet, key, n)
	}
	footer, err := readRange(ctx, objects, landing, key, fmt.Sprintf("bytes=%d-%d", size-8-n, size-9))
	if err != nil {
		return 0, err
	}
	rows, err := ParquetRows(footer)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return rows, nil
}

func countCSVRows(ctx context.Context, objects ObjectReader, landing string, keys []string, total int64) (int64, error) {
	var sampleBytes, sampleRows int64
	for _, key := range keys[:min(len(keys), csvSampleObjects)] {
		body, err := readRange(ctx, objects, landing, key, fmt.Sprintf("bytes=0-%d", csvSampleBytes-1))
		if err != nil {
			return 0, err
		}
		if end := bytes.LastIndexByte(body, '\n'); end >= 0 && int64(len(body)) == csvSampleBytes {
			body = body[:end+1]
		}
		sampleBytes += int64(len(body))
		sampleRows += int64(bytes.Count(body, []byte{'\n'}))
	}
	return estimate.CSVRows(total, sampleBytes, sampleRows), nil
}

// ParquetRows reads num_rows, field 3 of the Thrift compact FileMetaData struct of a Parquet footer.
func ParquetRows(footer []byte) (int64, error) {
	r := &compact{buf: footer}
	last := int16(0)
	for {
		id, kind, err := r.fieldHeader(&last)
		if err != nil {
			return 0, err
		}
		if kind == 0 {
			return 0, fmt.Errorf("%w: the footer has no row count", ErrNotParquet)
		}
		if id == 3 && kind == tI64 {
			v, err := r.varint()
			return int64(v>>1) ^ -(int64(v) & 1), err
		}
		if err := r.skip(kind); err != nil {
			return 0, err
		}
	}
}

const (
	tTrue = 1 + iota
	tFalse
	tByte
	tI16
	tI32
	tI64
	tDouble
	tBinary
	tList
	tSet
	tMap
	tStruct
)

type compact struct {
	buf []byte
	pos int
}

var errShort = fmt.Errorf("%w: the footer ends early", ErrNotParquet)

func (c *compact) byte1() (byte, error) {
	if c.pos >= len(c.buf) {
		return 0, errShort
	}
	c.pos++
	return c.buf[c.pos-1], nil
}

func (c *compact) varint() (uint64, error) {
	v, n := binary.Uvarint(c.buf[c.pos:])
	if n <= 0 {
		return 0, errShort
	}
	c.pos += n
	return v, nil
}

func (c *compact) advance(n uint64) error {
	if n > uint64(len(c.buf)-c.pos) {
		return errShort
	}
	c.pos += int(n)
	return nil
}

func (c *compact) fieldHeader(last *int16) (id int16, kind byte, err error) {
	b, err := c.byte1()
	if err != nil || b == 0 {
		return 0, 0, err
	}
	if delta := int16(b >> 4); delta != 0 {
		*last += delta
		return *last, b & 0x0f, nil
	}
	v, err := c.varint()
	*last = int16(v>>1) ^ -int16(v&1)
	return *last, b & 0x0f, err
}

func (c *compact) skip(kind byte) error {
	switch kind {
	case tTrue, tFalse:
		return nil
	case tByte:
		return c.advance(1)
	case tI16, tI32, tI64:
		_, err := c.varint()
		return err
	case tDouble:
		return c.advance(8)
	case tBinary:
		n, err := c.varint()
		if err != nil {
			return err
		}
		return c.advance(n)
	case tList, tSet:
		return c.skipList()
	case tMap:
		return c.skipMap()
	case tStruct:
		last := int16(0)
		for {
			_, k, err := c.fieldHeader(&last)
			if err != nil || k == 0 {
				return err
			}
			if err := c.skip(k); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%w: unknown Thrift type %d", ErrNotParquet, kind)
}

func (c *compact) skipList() error {
	b, err := c.byte1()
	if err != nil {
		return err
	}
	n, elem := uint64(b>>4), b&0x0f
	if n == 15 {
		if n, err = c.varint(); err != nil {
			return err
		}
	}
	return c.skipN(n, elem)
}

func (c *compact) skipN(n uint64, elem byte) error {
	for range n {
		if elem == tTrue || elem == tFalse {
			if err := c.advance(1); err != nil {
				return err
			}
			continue
		}
		if err := c.skip(elem); err != nil {
			return err
		}
	}
	return nil
}

func (c *compact) skipMap() error {
	n, err := c.varint()
	if err != nil || n == 0 {
		return err
	}
	b, err := c.byte1()
	if err != nil {
		return err
	}
	for range n {
		if err := c.skipN(1, b>>4); err != nil {
			return err
		}
		if err := c.skipN(1, b&0x0f); err != nil {
			return err
		}
	}
	return nil
}
