package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"sort"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	PollInterval = 10 * time.Second
	WaitLimit    = 15 * time.Minute
)

var ErrWaitTimeout = errors.New("dataset did not finish in time")

type APIError struct {
	Status int
	Body   *gen.Error
}

func (e *APIError) Error() string {
	if e.Body == nil {
		return fmt.Sprintf("%s %d", ErrUnexpectedStatus, e.Status)
	}
	if len(e.Body.Details) == 0 {
		return fmt.Sprintf("%d %s: %s", e.Status, e.Body.Code, e.Body.Message)
	}
	return fmt.Sprintf("%d %s: %s %v", e.Status, e.Body.Code, e.Body.Message, e.Body.Details)
}

func (e *APIError) Unwrap() error { return ErrUnexpectedStatus }

type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

type API struct {
	client *gen.ClientWithResponses
}

func NewAPI(doer gen.HttpRequestDoer, apiURL, idToken string) (*API, error) {
	c, err := gen.NewClientWithResponses(apiURL, gen.WithHTTPClient(doer), gen.WithRequestEditorFn(addBearer(idToken)))
	if err != nil {
		return nil, fmt.Errorf("build api client: %w", err)
	}
	return &API{client: c}, nil
}

func (a *API) RegisterDataset(ctx context.Context, reg gen.DatasetRegistration) (gen.DatasetUpload, error) {
	resp, err := a.client.PostDatasetsWithResponse(ctx, reg)
	if err != nil {
		return gen.DatasetUpload{}, fmt.Errorf("register dataset %s: %w", reg.Id, err)
	}
	if resp.JSON201 == nil {
		return gen.DatasetUpload{}, fmt.Errorf("register dataset %s: %w", reg.Id, pickError(resp.StatusCode(), resp.JSON400, resp.JSON409))
	}
	return *resp.JSON201, nil
}

func (a *API) FetchDataset(ctx context.Context, id string) (gen.Dataset, error) {
	resp, err := a.client.GetDatasetWithResponse(ctx, id, nil)
	if err != nil {
		return gen.Dataset{}, fmt.Errorf("fetch dataset %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.Dataset{}, fmt.Errorf("fetch dataset %s: %w", id, pickError(resp.StatusCode(), resp.JSON400, resp.JSON404))
	}
	return *resp.JSON200, nil
}

func (a *API) FetchDatasetProfile(ctx context.Context, id string) (gen.DatasetProfile, error) {
	resp, err := a.client.GetDatasetProfileWithResponse(ctx, id)
	if err != nil {
		return gen.DatasetProfile{}, fmt.Errorf("fetch profile %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409, resp.JSON502)
		return gen.DatasetProfile{}, fmt.Errorf("fetch profile %s: %w", id, failure)
	}
	return *resp.JSON200, nil
}

func pickError(status int, bodies ...*gen.Error) error {
	for _, body := range bodies {
		if body != nil {
			return &APIError{Status: status, Body: body}
		}
	}
	return &APIError{Status: status}
}

func UploadFile(ctx context.Context, doer gen.HttpRequestDoer, upload gen.PresignedPost, fileName string, file io.Reader, size int64) error {
	head, tail, contentType, err := buildUploadForm(upload.Fields, fileName)
	if err != nil {
		return fmt.Errorf("upload %s: %w", fileName, err)
	}
	body := io.MultiReader(bytes.NewReader(head), io.LimitReader(file, size), bytes.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, upload.Url, body)
	if err != nil {
		return fmt.Errorf("upload %s: %w", fileName, err)
	}
	req.ContentLength = int64(len(head)) + size + int64(len(tail))
	req.Header.Set("Content-Type", contentType)
	resp, err := doer.Do(req)
	if err != nil {
		return fmt.Errorf("upload %s: %w", fileName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("upload %s: %w %d: %s", fileName, ErrUnexpectedStatus, resp.StatusCode, detail)
	}
	return nil
}

func buildUploadForm(fields map[string]string, fileName string) (head, tail []byte, contentType string, err error) {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := form.WriteField(name, fields[name]); err != nil {
			return nil, nil, "", fmt.Errorf("write field %s: %w", name, err)
		}
	}
	if _, err := form.CreateFormFile("file", fileName); err != nil {
		return nil, nil, "", fmt.Errorf("write file part: %w", err)
	}
	return buf.Bytes(), []byte("\r\n--" + form.Boundary() + "--\r\n"), form.FormDataContentType(), nil
}

func WaitForDataset(ctx context.Context, fetch func(context.Context) (gen.Dataset, error), clock Clock, limit time.Duration) (gen.Dataset, error) {
	deadline := clock.Now().Add(limit)
	for {
		d, err := fetch(ctx)
		if err != nil {
			return gen.Dataset{}, err
		}
		if d.Status == gen.READY || d.Status == gen.FAILED {
			return d, nil
		}
		if !clock.Now().Before(deadline) {
			return d, fmt.Errorf("dataset %s is still %s after %s: %w", d.Id, d.Status, limit, ErrWaitTimeout)
		}
		if err := clock.Sleep(ctx, PollInterval); err != nil {
			return d, fmt.Errorf("wait for dataset %s: %w", d.Id, err)
		}
	}
}
