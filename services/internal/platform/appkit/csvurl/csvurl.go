package csvurl

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	AppID       = "csv-url-connector"
	URLKey      = "url"
	CallTimeout = 9 * time.Minute
	fileField   = "file"
)

var (
	ErrBadURL   = errors.New("the url must be an https URL")
	ErrTooLarge = errors.New("the file is larger than the stage's ingest limit")
	ErrEmpty    = errors.New("the source returned an empty file")
)

type Deps struct {
	Transport http.RoundTripper
	Hosts     []string
	TempDir   string
}

func PullCSV(ctx context.Context, deps Deps, req app.ConnectorRequest) (app.ChannelReply, error) {
	src, err := checkURL(req.Config[URLKey])
	if err != nil {
		return appkit.FailReply(err), nil
	}
	if !slices.Contains(deps.Hosts, src.Hostname()) {
		return appkit.FailReply(fmt.Errorf("%s: %w", src.Hostname(), appkit.ErrHostNotAllowed)), nil
	}
	file, size, err := download(ctx, deps, src, req.MaxBytes)
	if err != nil {
		return appkit.FailReply(err), nil
	}
	defer func() { _ = file.Close(); _ = os.Remove(file.Name()) }()
	if err := upload(ctx, deps, req.Upload, file, size); err != nil {
		return appkit.FailReply(err), nil
	}
	return appkit.SentReply(map[string]any{"bytes": size, "source": src.Hostname()})
}

func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%q: %w", raw, ErrBadURL)
	}
	return u, nil
}

func buildClient(deps Deps, host string) *http.Client {
	return &http.Client{Timeout: CallTimeout, Transport: appkit.AllowHosts(deps.Transport, []string{host})}
}

func download(ctx context.Context, deps Deps, src *url.URL, maxBytes int64) (*os.File, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.String(), http.NoBody)
	if err != nil {
		return nil, 0, fmt.Errorf("build source request: %w", err)
	}
	resp, err := buildClient(deps, src.Hostname()).Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("fetch source: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if err := appkit.CheckStatus(resp, "fetch source"); err != nil {
		return nil, 0, err
	}
	if resp.ContentLength > maxBytes {
		return nil, 0, fmt.Errorf("%d bytes: %w", resp.ContentLength, ErrTooLarge)
	}
	body, err := openBody(resp.Body, src)
	if err != nil {
		return nil, 0, err
	}
	file, err := os.CreateTemp(deps.TempDir, "csv-url-*.csv")
	if err != nil {
		return nil, 0, fmt.Errorf("create temp file: %w", err)
	}
	size, err := io.Copy(file, io.LimitReader(body, maxBytes+1))
	switch {
	case err != nil:
		err = fmt.Errorf("read source: %w", err)
	case size > maxBytes:
		err = fmt.Errorf("more than %d bytes: %w", maxBytes, ErrTooLarge)
	case size == 0:
		err = ErrEmpty
	}
	if err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, 0, err
	}
	return file, size, nil
}

func openBody(body io.Reader, src *url.URL) (io.Reader, error) {
	if !strings.HasSuffix(src.Path, ".gz") {
		return body, nil
	}
	gz, err := gzip.NewReader(body)
	if err != nil {
		return nil, fmt.Errorf("open gzip source: %w", err)
	}
	return gz, nil
}

func upload(ctx context.Context, deps Deps, target app.UploadTarget, file *os.File, size int64) error {
	dest, err := checkURL(target.URL)
	if err != nil {
		return fmt.Errorf("upload target: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind temp file: %w", err)
	}
	head, tail, contentType, err := buildForm(target.Fields)
	if err != nil {
		return err
	}
	body := io.MultiReader(bytes.NewReader(head), file, bytes.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dest.String(), body)
	if err != nil {
		return fmt.Errorf("build upload request: %w", err)
	}
	req.ContentLength = int64(len(head)) + size + int64(len(tail))
	req.Header.Set("Content-Type", contentType)
	resp, err := buildClient(deps, dest.Hostname()).Do(req)
	if err != nil {
		return fmt.Errorf("upload: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	return appkit.CheckStatus(resp, "upload")
}

func buildForm(fields map[string]string) (head, tail []byte, contentType string, err error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	names := make([]string, 0, len(fields))
	for k := range fields {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if err := w.WriteField(k, fields[k]); err != nil {
			return nil, nil, "", fmt.Errorf("write form field %s: %w", k, err)
		}
	}
	if _, err := w.CreateFormFile(fileField, app.ConnectorFileName); err != nil {
		return nil, nil, "", fmt.Errorf("write form file: %w", err)
	}
	head = bytes.Clone(buf.Bytes())
	buf.Reset()
	if err := w.Close(); err != nil {
		return nil, nil, "", fmt.Errorf("close form: %w", err)
	}
	return head, buf.Bytes(), w.FormDataContentType(), nil
}
