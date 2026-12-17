package logrun

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

const (
	PartBytes         = int64(128) << 20
	BigGzipBytes      = int64(256) << 20
	DefaultArchiveMax = int64(2) << 30
	sampleBytes       = int64(1) << 20
	sampleFiles       = 10
	WorkPrefix        = "logwork/"
	StatePrefix       = "logstate/"
)

var (
	ErrArchiveTooLarge = errors.New("an archive is larger than the stage cap logs.archiveMaxBytes")
	ErrNoLogFiles      = errors.New("the run has no log file to read")
)

// ObjectStore is the part of S3 the unpack and commit steps call, as the ingest role.
type ObjectStore interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	CopyObject(ctx context.Context, in *s3.CopyObjectInput, opts ...func(*s3.Options)) (*s3.CopyObjectOutput, error)
}

// Unpacker turns the landed files of one run into the log job's input: archives and large .gz files become .gz
// parts of about 128 MB uncompressed, because Spark reads one .gz in one task and an archive on one executor.
type Unpacker struct {
	S3         ObjectStore
	Landing    string
	Account    string
	TempDir    string
	ArchiveMax int64
	PartBytes  int64
	Rate       estimate.Rates
}

// Input is the log job's input and its size in lines.
type Input struct {
	Files     []string          `json:"files"`
	Bytes     int64             `json:"bytes"`
	Lines     int64             `json:"lines"`
	LinesFrom string            `json:"linesFrom"`
	Unpacked  int               `json:"unpacked"`
	Parts     int               `json:"parts"`
	Estimate  estimate.Estimate `json:"estimate"`
	Minutes   int               `json:"minutes"`
}

// RunPrefix is where run r of a log dataset keeps its work: unpacked parts, event rows and masked other lines.
func RunPrefix(dataset string, run int) string {
	return fmt.Sprintf("%s%s/%d/", WorkPrefix, dataset, run)
}

func isArchive(key string) bool {
	k := strings.ToLower(key)
	return strings.HasSuffix(k, ".zip") || strings.HasSuffix(k, ".tar.gz") || strings.HasSuffix(k, ".tgz")
}

func needsUnpack(key string, size int64) bool {
	return isArchive(key) || (strings.HasSuffix(strings.ToLower(key), ".gz") && size > BigGzipBytes)
}

func (u Unpacker) Unpack(ctx context.Context, dataset string, run int) (Input, error) {
	files, err := u.readLanded(ctx, dataset, run)
	if err != nil {
		return Input{}, err
	}
	out, counted, pass, err := u.unpackAll(ctx, dataset, run, files)
	if err != nil {
		return Input{}, err
	}
	var passBytes int64
	for _, uri := range pass {
		size, err := u.uncompressedSize(ctx, uri)
		if err != nil {
			return Input{}, err
		}
		passBytes += size
	}
	out.Files = append(out.Files, pass...)
	if len(out.Files) == 0 {
		return Input{}, ErrNoLogFiles
	}
	out.Bytes += passBytes
	mean, err := u.meanLineBytes(ctx, out.Files)
	if err != nil {
		return Input{}, err
	}
	out.Lines = counted + int64(float64(passBytes)/mean)
	out.LinesFrom = fmt.Sprintf("%d lines counted in unpacked parts, plus %d bytes over %.0f bytes a line from the first MB of %d files", counted, passBytes, mean, min(len(out.Files), sampleFiles))
	out.Estimate = estimate.Glue(out.Lines, u.Rate)
	out.Minutes = source.TimeoutMinutes(out.Estimate)
	return out, u.putJSON(ctx, RunPrefix(dataset, run)+"_input.json", out)
}

func (u Unpacker) unpackAll(ctx context.Context, dataset string, run int, files []landed) (out Input, counted int64, pass []string, err error) {
	for _, f := range files {
		key := strings.TrimPrefix(f.uri, "s3://"+u.Landing+"/")
		if !needsUnpack(key, f.size) {
			pass = append(pass, f.uri)
			continue
		}
		if isArchive(key) && f.size > u.ArchiveMax {
			return out, 0, nil, fmt.Errorf("%w: %s is %d bytes, the cap is %d", ErrArchiveTooLarge, key, f.size, u.ArchiveMax)
		}
		w := &partWriter{u: u, ctx: ctx, prefix: RunPrefix(dataset, run) + "in/"}
		if err := u.unpackOne(ctx, key, w); err != nil {
			return out, 0, nil, err
		}
		out.Files = append(out.Files, w.uris...)
		out.Unpacked++
		out.Parts += len(w.uris)
		out.Bytes += w.total
		counted += w.lines
	}
	return out, counted, pass, nil
}

type landed struct {
	uri  string
	size int64
}

func (u Unpacker) readLanded(ctx context.Context, dataset string, run int) ([]landed, error) {
	var m struct {
		Objects []source.Object `json:"objects"`
		Files   []string        `json:"files"`
	}
	if err := u.getJSON(ctx, source.ManifestKey(dataset, run), &m); err != nil {
		return nil, err
	}
	sizes := map[string]int64{}
	for _, o := range m.Objects {
		sizes[path.Base(o.Key)] = o.Size
	}
	out := make([]landed, 0, len(m.Files))
	for _, f := range m.Files {
		name := path.Base(f)
		size, ok := sizes[name]
		if !ok {
			size = sizes[name[strings.LastIndex(name, "__")+2:]]
		}
		out = append(out, landed{uri: f, size: size})
	}
	return out, nil
}

func (u Unpacker) getJSON(ctx context.Context, key string, into any) error {
	got, err := u.S3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(u.Landing), Key: aws.String(key), ExpectedBucketOwner: aws.String(u.Account)})
	if err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}
	defer got.Body.Close()
	if err := json.NewDecoder(got.Body).Decode(into); err != nil {
		return fmt.Errorf("decode %s: %w", key, err)
	}
	return nil
}

func (u Unpacker) putJSON(ctx context.Context, key string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	return u.put(ctx, key, raw, "application/json")
}

func (u Unpacker) put(ctx context.Context, key string, body []byte, kind string) error {
	_, err := u.S3.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(u.Landing), Key: aws.String(key), Body: bytes.NewReader(body),
		ContentType: aws.String(kind), ExpectedBucketOwner: aws.String(u.Account)})
	if err != nil {
		return fmt.Errorf("write %s: %w", key, err)
	}
	return nil
}

func (u Unpacker) open(ctx context.Context, key string) (io.ReadCloser, error) {
	got, err := u.S3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(u.Landing), Key: aws.String(key), ExpectedBucketOwner: aws.String(u.Account)})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	return got.Body, nil
}

func (u Unpacker) unpackOne(ctx context.Context, key string, w *partWriter) error {
	lower := strings.ToLower(key)
	if strings.HasSuffix(lower, ".zip") {
		return u.unpackZip(ctx, key, w)
	}
	body, err := u.open(ctx, key)
	if err != nil {
		return err
	}
	defer body.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(body, 1<<20))
	if err != nil {
		return fmt.Errorf("open %s: %w", key, err)
	}
	if strings.HasSuffix(lower, ".gz") && !strings.HasSuffix(lower, ".tar.gz") {
		return w.copyEntry(strings.TrimSuffix(path.Base(key), ".gz"), gz)
	}
	return unpackTar(tar.NewReader(gz), w)
}

func unpackTar(tr *tar.Reader, w *partWriter) error {
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the tar archive: %w", err)
		}
		if h.Typeflag == tar.TypeReg && source.IsLogFile(h.Name) {
			if err := w.copyEntry(h.Name, tr); err != nil {
				return err
			}
		}
	}
}

func (u Unpacker) unpackZip(ctx context.Context, key string, w *partWriter) error {
	body, err := u.open(ctx, key)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(u.TempDir, "logs-*.zip")
	if err != nil {
		_ = body.Close()
		return fmt.Errorf("make a temp file for %s: %w", key, err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size, err := io.Copy(tmp, body)
	_ = body.Close()
	if err != nil {
		return fmt.Errorf("download %s: %w", key, err)
	}
	zr, err := zip.NewReader(tmp, size)
	if err != nil {
		return fmt.Errorf("open %s: %w", key, err)
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !source.IsLogFile(f.Name) || strings.HasPrefix(path.Base(f.Name), ".") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("open %s in %s: %w", f.Name, key, err)
		}
		err = w.copyEntry(f.Name, rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// partWriter cuts one entry's lines into .gz parts of about PartBytes uncompressed, never inside a line.
type partWriter struct {
	u      Unpacker
	ctx    context.Context
	prefix string
	uris   []string
	total  int64
	lines  int64
}

func (w *partWriter) copyEntry(name string, r io.Reader) error {
	base := strings.ReplaceAll(strings.TrimPrefix(name, "/"), "/", "__")
	limit := w.u.PartBytes
	if limit <= 0 {
		limit = PartBytes
	}
	sc := bufio.NewReaderSize(r, 4<<20)
	for part := 1; ; part++ {
		var buf bytes.Buffer
		gz, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		written, lines, done, err := copyLines(sc, gz, limit)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if err := gz.Close(); err != nil {
			return fmt.Errorf("compress %s: %w", name, err)
		}
		if written > 0 {
			key := fmt.Sprintf("%s%s.part-%05d.gz", w.prefix, base, part)
			if err := w.u.put(w.ctx, key, buf.Bytes(), "application/gzip"); err != nil {
				return err
			}
			w.uris = append(w.uris, "s3://"+w.u.Landing+"/"+key)
			w.total += written
			w.lines += lines
		}
		if done {
			return nil
		}
	}
}

func copyLines(r *bufio.Reader, w io.Writer, limit int64) (written, lines int64, done bool, err error) {
	for written < limit {
		line, rerr := r.ReadBytes('\n')
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				line = append(line, '\n')
			}
			if _, err := w.Write(line); err != nil {
				return written, lines, false, err
			}
			written += int64(len(line))
			lines++
		}
		if errors.Is(rerr, io.EOF) {
			return written, lines, true, nil
		}
		if rerr != nil {
			return written, lines, false, rerr
		}
	}
	return written, lines, false, nil
}

// uncompressedSize is a plain file's size, or a .gz file's size from its trailer (ISIZE, the last 4 bytes).
func (u Unpacker) uncompressedSize(ctx context.Context, uri string) (int64, error) {
	key := strings.TrimPrefix(uri, "s3://"+u.Landing+"/")
	got, err := u.S3.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(u.Landing), Key: aws.String(key), Range: aws.String("bytes=-4"), ExpectedBucketOwner: aws.String(u.Account)})
	if err != nil {
		return 0, fmt.Errorf("read the end of %s: %w", key, err)
	}
	defer got.Body.Close()
	size := aws.ToInt64(got.ContentLength)
	if got.ContentRange != nil {
		if i := strings.LastIndex(*got.ContentRange, "/"); i >= 0 {
			_, _ = fmt.Sscan((*got.ContentRange)[i+1:], &size)
		}
	}
	if !strings.HasSuffix(strings.ToLower(key), ".gz") {
		return size, nil
	}
	tail, err := io.ReadAll(got.Body)
	if err != nil || len(tail) < 4 {
		return 0, fmt.Errorf("read the gzip trailer of %s: %w", key, err)
	}
	return int64(binary.LittleEndian.Uint32(tail[len(tail)-4:])), nil
}

func (u Unpacker) meanLineBytes(ctx context.Context, uris []string) (float64, error) {
	var bytesRead, lines int64
	for _, uri := range uris[:min(len(uris), sampleFiles)] {
		key := strings.TrimPrefix(uri, "s3://"+u.Landing+"/")
		body, err := u.open(ctx, key)
		if err != nil {
			return 0, err
		}
		var r io.Reader = body
		if strings.HasSuffix(strings.ToLower(key), ".gz") {
			if r, err = gzip.NewReader(body); err != nil {
				_ = body.Close()
				return 0, fmt.Errorf("open %s: %w", key, err)
			}
		}
		head, _ := io.ReadAll(io.LimitReader(r, sampleBytes))
		_ = body.Close()
		bytesRead += int64(len(head))
		lines += int64(bytes.Count(head, []byte{'\n'}))
	}
	if lines == 0 {
		return float64(max(bytesRead, 1)), nil
	}
	return float64(bytesRead) / float64(lines), nil
}
