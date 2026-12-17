package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3API is the part of the S3 client the copier calls.
type S3API interface {
	ListObjectsV2(ctx context.Context, in *s3.ListObjectsV2Input, opts ...func(*s3.Options)) (*s3.ListObjectsV2Output, error)
	HeadObject(ctx context.Context, in *s3.HeadObjectInput, opts ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	CopyObject(ctx context.Context, in *s3.CopyObjectInput, opts ...func(*s3.Options)) (*s3.CopyObjectOutput, error)
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPartCopy(ctx context.Context, in *s3.UploadPartCopyInput, opts ...func(*s3.Options)) (*s3.UploadPartCopyOutput, error)
	ListParts(ctx context.Context, in *s3.ListPartsInput, opts ...func(*s3.Options)) (*s3.ListPartsOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	ListMultipartUploads(ctx context.Context, in *s3.ListMultipartUploadsInput, opts ...func(*s3.Options)) (*s3.ListMultipartUploadsOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

var (
	ErrSourceChanged = errors.New("a source object changed during the import")
	ErrPartMissing   = errors.New("a part of a large object is missing or short")
	ErrListTooSlow   = errors.New("the listing did not end in time")
)

// Copier moves source bytes into the landing bucket with S3 server-side copies; it never reads the bytes.
type Copier struct {
	S3          S3API
	Landing     string
	Account     string
	StageRegion string
	MaxObjects  int
	ListBudget  time.Duration
	Now         func() time.Time
	Fetch       *Fetcher
}

// Listing is what an import's list step found and planned.
type Listing struct {
	Objects   int64    `json:"objects"`
	Bytes     int64    `json:"bytes"`
	Format    string   `json:"format"`
	Items     int      `json:"items"`
	Completes int      `json:"completes"`
	Estimate  Estimate `json:"estimate"`
	ItemsKey  string   `json:"itemsKey"`
	DoneKey   string   `json:"completesKey"`
	DataURI   string   `json:"dataUri"`
}

func ownerOf(s Source) *string {
	if s.OwnerAccount == "" {
		return nil
	}
	return aws.String(s.OwnerAccount)
}

func (c Copier) CheckAccess(ctx context.Context, s Source) Check {
	out := Check{CheckedAt: c.Now().UTC()}
	if s.Kind == KindURL {
		return c.checkURL(ctx, s, out)
	}
	list, err := c.S3.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix), MaxKeys: aws.Int32(1), ExpectedBucketOwner: ownerOf(s)})
	if err != nil {
		out.Problems = append(out.Problems, describeAccessError(err, "list "+s.Bucket+"/"+s.Prefix, "s3:ListBucket on the bucket with the s3:prefix condition"))
		return out
	}
	if len(list.Contents) == 0 {
		out.Problems = append(out.Problems, "no object under "+s.Bucket+"/"+s.Prefix)
		return out
	}
	key := aws.ToString(list.Contents[0].Key)
	out.SampleKey = key
	if _, err := c.S3.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(key), ExpectedBucketOwner: ownerOf(s)}); err != nil {
		out.Problems = append(out.Problems, describeAccessError(err, "read "+key, "s3:GetObject on the prefix, and kms:Decrypt through S3 when the bucket uses SSE-KMS"))
		return out
	}
	out.OK = true
	return out
}

func (c Copier) checkURL(ctx context.Context, s Source, out Check) Check {
	r, err := HeadURL(ctx, c.Fetch.HTTP, s.FileURLs()[0])
	if err != nil {
		out.Problems = append(out.Problems, "the copier could not read the URL: "+err.Error())
		return out
	}
	out.OK, out.SampleKey = true, r.URL
	if !r.Ranges {
		out.Problems = append(out.Problems, fmt.Sprintf("the server takes no byte ranges, so the file is copied in one stream of at most %d GiB", StreamMaxBytes>>30))
	}
	return out
}

func describeAccessError(err error, what, grant string) string {
	var api smithy.APIError
	if errors.As(err, &api) && (api.ErrorCode() == "AccessDenied" || api.ErrorCode() == "Forbidden" || strings.Contains(api.ErrorCode(), "403")) {
		return "the copier may not " + what + ": the bucket owner must allow " + grant + " for the copier role"
	}
	if errors.As(err, &api) && api.ErrorCode() == "NoSuchBucket" {
		return "the bucket does not exist"
	}
	return "the copier could not " + what + ": " + err.Error()
}

// ListSource lists the prefix, plans the copy, opens the multipart uploads and writes the manifest and plan files.
func (c Copier) ListSource(ctx context.Context, s Source, dataset string, version int) (Listing, error) {
	kept, format, plan, err := c.planSource(ctx, s, dataset, version)
	if err != nil {
		return Listing{}, err
	}
	if err := c.openUploads(ctx, &plan); err != nil {
		return Listing{}, err
	}
	itemsKey, doneKey := PlanKeys(dataset, version)
	writes := map[string]any{ManifestKey(dataset, version): map[string]any{"source": s.ID, "bucket": s.Bucket, "prefix": s.Prefix, "format": format, "objects": kept,
		"files": plan.LandedFiles(c.Landing)},
		itemsKey: plan.Items, doneKey: plan.Completes}
	for key, body := range writes {
		if err := c.putJSON(ctx, key, body); err != nil {
			return Listing{}, err
		}
	}
	est := EstimateCopy(plan, kept, s.Region, c.StageRegion)
	return Listing{Objects: est.Objects, Bytes: est.Bytes, Format: format, Items: len(plan.Items), Completes: len(plan.Completes), Estimate: est,
		ItemsKey: itemsKey, DoneKey: doneKey, DataURI: "s3://" + c.Landing + "/" + DataPrefix(dataset, version)}, nil
}

func (c Copier) planSource(ctx context.Context, s Source, dataset string, version int) ([]Object, string, Plan, error) {
	if s.Kind == KindURL {
		return c.planURLs(ctx, s.FileURLs(), dataset, version)
	}
	objs, err := c.listAll(ctx, s)
	if err != nil {
		return nil, "", Plan{}, err
	}
	kept, format, err := SelectObjects(objs, s.Prefix, s.Include, c.MaxObjects)
	if err != nil {
		return nil, "", Plan{}, err
	}
	plan, err := BuildPlan(kept, dataset, version, s.Prefix)
	return kept, format, plan, err
}

// planURLs reads each file's size and ETag with one HEAD and plans its copy; all files of one source share a format.
func (c Copier) planURLs(ctx context.Context, urls []string, dataset string, version int) ([]Object, string, Plan, error) {
	objs := make([]Object, 0, len(urls))
	all := Plan{Items: []Item{}, Completes: []Complete{}}
	format := ""
	for _, raw := range urls {
		r, err := HeadURL(ctx, c.Fetch.HTTP, raw)
		if err != nil {
			return nil, "", Plan{}, err
		}
		f := DetectFormat(path.Base(mustPath(r.URL)))
		if format != "" && f != format {
			return nil, "", Plan{}, fmt.Errorf("%w: %s is %s after %s files", ErrMixed, r.URL, f, format)
		}
		format = f
		plan, err := PlanURL(r, dataset, version)
		if err != nil {
			return nil, "", Plan{}, err
		}
		all.Items = append(all.Items, plan.Items...)
		all.Completes = append(all.Completes, plan.Completes...)
		objs = append(objs, Object{Key: r.URL, Size: r.Length, ETag: r.ETag})
	}
	return objs, format, all, nil
}

func (c Copier) listAll(ctx context.Context, s Source) ([]Object, error) {
	var out []Object
	deadline := c.Now().Add(c.ListBudget)
	in := &s3.ListObjectsV2Input{Bucket: aws.String(s.Bucket), Prefix: aws.String(s.Prefix), ExpectedBucketOwner: ownerOf(s)}
	for {
		page, err := c.S3.ListObjectsV2(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list %s/%s: %w", s.Bucket, s.Prefix, err)
		}
		for _, o := range page.Contents {
			out = append(out, Object{Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size), ETag: aws.ToString(o.ETag), LastModified: aws.ToTime(o.LastModified)})
		}
		if len(out) > c.MaxObjects*4 {
			return nil, fmt.Errorf("%w: more than %d keys under the prefix", ErrTooMany, c.MaxObjects*4)
		}
		if !aws.ToBool(page.IsTruncated) {
			return out, nil
		}
		if c.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %d keys after %s", ErrListTooSlow, len(out), c.ListBudget)
		}
		in.ContinuationToken = page.NextContinuationToken
	}
}

func (c Copier) openUploads(ctx context.Context, p *Plan) error {
	ids := map[string]string{}
	for _, cm := range p.Completes {
		out, err := c.S3.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(c.Landing), Key: aws.String(cm.Dest),
			ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme, ChecksumType: types.ChecksumTypeFullObject, ExpectedBucketOwner: aws.String(c.Account)})
		if err != nil {
			return fmt.Errorf("open the upload of %s: %w", cm.Key, err)
		}
		ids[cm.Dest] = aws.ToString(out.UploadId)
	}
	p.SetUploadIDs(ids)
	return nil
}

func (c Copier) putJSON(ctx context.Context, key string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode %s: %w", key, err)
	}
	_, err = c.S3.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(c.Landing), Key: aws.String(key), Body: bytes.NewReader(raw),
		ContentType: aws.String("application/json"), ExpectedBucketOwner: aws.String(c.Account)})
	if err != nil {
		return fmt.Errorf("write %s: %w", key, err)
	}
	return nil
}

// CopyItems copies one batch of the plan, skipping whole objects whose landing copy already has the planned size.
func (c Copier) CopyItems(ctx context.Context, s Source, items []Item) error {
	for i := range items {
		if err := c.copyItem(ctx, s, &items[i]); err != nil {
			return err
		}
	}
	return nil
}

func (c Copier) copyItem(ctx context.Context, s Source, it *Item) error {
	from := s.Bucket + "/" + escapeKey(it.Key)
	switch it.Op {
	case "urlpart":
		return c.Fetch.CopyPart(ctx, *it)
	case "urlstream":
		return c.streamOnce(ctx, *it)
	case "part":
		_, err := c.S3.UploadPartCopy(ctx, &s3.UploadPartCopyInput{Bucket: aws.String(c.Landing), Key: aws.String(it.Dest), UploadId: aws.String(it.UploadID),
			PartNumber: aws.Int32(int32(it.Part)), CopySource: aws.String(from), CopySourceRange: aws.String(it.Range), CopySourceIfMatch: aws.String(it.ETag),
			ExpectedSourceBucketOwner: ownerOf(s), ExpectedBucketOwner: aws.String(c.Account)})
		return describeCopyError(err, it.Key)
	}
	landed, err := c.landedSize(ctx, it.Dest)
	if err != nil || landed == it.Size {
		return err
	}
	_, err = c.S3.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(c.Landing), Key: aws.String(it.Dest), CopySource: aws.String(from),
		CopySourceIfMatch: aws.String(it.ETag), ExpectedSourceBucketOwner: ownerOf(s), ExpectedBucketOwner: aws.String(c.Account),
		ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme})
	return describeCopyError(err, it.Key)
}

func (c Copier) streamOnce(ctx context.Context, it Item) error {
	landed, err := c.landedSize(ctx, it.Dest)
	if err != nil || (landed >= 0 && landed == it.Size) {
		return err
	}
	return c.Fetch.Stream(ctx, it)
}

func describeCopyError(err error, key string) error {
	var api smithy.APIError
	if errors.As(err, &api) && api.ErrorCode() == "PreconditionFailed" {
		return fmt.Errorf("%w: %s", ErrSourceChanged, key)
	}
	if err != nil {
		return fmt.Errorf("copy %s: %w", key, err)
	}
	return nil
}

func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(url.QueryEscape(p), "+", "%20")
	}
	return strings.Join(parts, "/")
}

func (c Copier) landedSize(ctx context.Context, key string) (int64, error) {
	out, err := c.S3.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(c.Landing), Prefix: aws.String(key), MaxKeys: aws.Int32(1), ExpectedBucketOwner: aws.String(c.Account)})
	if err != nil {
		return 0, fmt.Errorf("list the landing copy %s: %w", key, err)
	}
	if len(out.Contents) == 0 || aws.ToString(out.Contents[0].Key) != key {
		return -1, nil
	}
	return aws.ToInt64(out.Contents[0].Size), nil
}

// CompleteUpload ends a large object's upload once its parts are all there with the planned sizes.
func (c Copier) CompleteUpload(ctx context.Context, cm Complete) error {
	landed, err := c.landedSize(ctx, cm.Dest)
	if err != nil || landed == cm.Size {
		return err
	}
	parts, err := c.readParts(ctx, cm)
	if err != nil {
		return err
	}
	_, err = c.S3.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: aws.String(c.Landing), Key: aws.String(cm.Dest), UploadId: aws.String(cm.UploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}, ChecksumType: types.ChecksumTypeFullObject, ExpectedBucketOwner: aws.String(c.Account)})
	if err != nil {
		return fmt.Errorf("complete %s: %w", cm.Key, err)
	}
	if landed, err = c.landedSize(ctx, cm.Dest); err != nil || landed != cm.Size {
		return errors.Join(err, fmt.Errorf("%w: %s has %d bytes, the source has %d", ErrPartMissing, cm.Key, landed, cm.Size))
	}
	return nil
}

func (c Copier) readParts(ctx context.Context, cm Complete) ([]types.CompletedPart, error) {
	var parts []types.CompletedPart
	in := &s3.ListPartsInput{Bucket: aws.String(c.Landing), Key: aws.String(cm.Dest), UploadId: aws.String(cm.UploadID), ExpectedBucketOwner: aws.String(c.Account)}
	for {
		out, err := c.S3.ListParts(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list the parts of %s: %w", cm.Key, err)
		}
		for _, p := range out.Parts {
			parts = append(parts, types.CompletedPart{PartNumber: p.PartNumber, ETag: p.ETag, ChecksumCRC64NVME: p.ChecksumCRC64NVME})
			if want := min(cm.PartSize, cm.Size-int64(aws.ToInt32(p.PartNumber)-1)*cm.PartSize); aws.ToInt64(p.Size) != want {
				return nil, fmt.Errorf("%w: part %d of %s has %d bytes, want %d", ErrPartMissing, aws.ToInt32(p.PartNumber), cm.Key, aws.ToInt64(p.Size), want)
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		in.PartNumberMarker = out.NextPartNumberMarker
	}
	slices.SortFunc(parts, func(a, b types.CompletedPart) int { return int(aws.ToInt32(a.PartNumber) - aws.ToInt32(b.PartNumber)) })
	if len(parts) != cm.Parts {
		return nil, fmt.Errorf("%w: %s has %d of %d parts", ErrPartMissing, cm.Key, len(parts), cm.Parts)
	}
	return parts, nil
}

// AbortUploads ends every open multipart upload of one import, so a failed import leaves no parts.
func (c Copier) AbortUploads(ctx context.Context, dataset string, version int) (int, error) {
	prefix := DataPrefix(dataset, version)
	out, err := c.S3.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: aws.String(c.Landing), Prefix: aws.String(prefix), ExpectedBucketOwner: aws.String(c.Account)})
	if err != nil {
		return 0, fmt.Errorf("list the open uploads under %s: %w", prefix, err)
	}
	for _, u := range out.Uploads {
		if _, err := c.S3.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: aws.String(c.Landing), Key: u.Key, UploadId: u.UploadId, ExpectedBucketOwner: aws.String(c.Account)}); err != nil {
			return 0, fmt.Errorf("abort the upload of %s: %w", aws.ToString(u.Key), err)
		}
	}
	return len(out.Uploads), nil
}
