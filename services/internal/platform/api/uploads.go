package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// UploadDeps run uploads in parts for files over 1 GiB, up to MaxBytes.
type UploadDeps struct {
	Parts    dataset.Multipart
	Versions dataset.PendingFailer
	MaxBytes int64
}

func (s *Server) registerMultipart(ctx context.Context, reg dataset.Registration) (gen.PostDatasetsResponseObject, error) {
	maxBytes := s.deps.Uploads.MaxBytes
	if maxBytes == 0 {
		maxBytes = dataset.DefaultMaxBytes
	}
	d, err := dataset.RegisterMultipartDataset(ctx, s.deps.Datasets, s.deps.Uploads.Parts, reg, maxBytes, s.deps.Now())
	if err != nil {
		return nil, err
	}
	up := convertMultipart(*d.Multipart)
	return gen.PostDatasets201JSONResponse{Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), Multipart: &up}, nil
}

func convertMultipart(m dataset.MultipartUpload) gen.MultipartUpload {
	return gen.MultipartUpload{UploadId: m.ID, Key: m.Key, Size: m.Size, PartSize: m.PartSize, PartCount: m.PartCount}
}

func (s *Server) PresignUploadParts(ctx context.Context, req gen.PresignUploadPartsRequestObject) (gen.PresignUploadPartsResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	urls, expires, err := dataset.PresignParts(ctx, s.deps.Datasets, s.deps.Uploads.Parts, req.Id, req.Body.Version, req.Body.PartNumbers, s.deps.Now())
	if err != nil {
		return nil, err
	}
	out := gen.PresignUploadParts200JSONResponse{ExpiresAt: expires}
	for _, u := range urls {
		out.Urls = append(out.Urls, gen.UploadPartURL{Part: u.Number, Url: u.URL})
	}
	return out, nil
}

func (s *Server) GetUpload(ctx context.Context, req gen.GetUploadRequestObject) (gen.GetUploadResponseObject, error) {
	d, parts, err := dataset.ReadUploadedParts(ctx, s.deps.Datasets, s.deps.Uploads.Parts, req.Id, req.Params.Version)
	if err != nil {
		return nil, err
	}
	out := gen.GetUpload200JSONResponse{Id: d.ID, Version: d.Version, Multipart: convertMultipart(*d.Multipart), Parts: make([]gen.UploadedPart, len(parts))}
	for i, p := range parts {
		out.Parts[i] = gen.UploadedPart{Part: p.Number, Etag: p.ETag, Size: &p.Size}
	}
	return out, nil
}

func (s *Server) CompleteUpload(ctx context.Context, req gen.CompleteUploadRequestObject) (gen.CompleteUploadResponseObject, error) {
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	parts := make([]dataset.Part, len(req.Body.Parts))
	for i, p := range req.Body.Parts {
		parts[i] = dataset.Part{Number: p.Part, ETag: p.Etag}
	}
	if err := dataset.CompleteMultipart(ctx, s.deps.Datasets, s.deps.Uploads.Parts, req.Id, req.Body.Version, parts); err != nil {
		return nil, err
	}
	return gen.CompleteUpload202JSONResponse{Id: req.Id, Version: req.Body.Version, Status: gen.PENDINGUPLOAD}, nil
}

func (s *Server) AbortUpload(ctx context.Context, req gen.AbortUploadRequestObject) (gen.AbortUploadResponseObject, error) {
	if err := dataset.AbortMultipart(ctx, s.deps.Datasets, s.deps.Uploads.Parts, s.deps.Uploads.Versions, req.Id, req.Params.Version, s.deps.Now()); err != nil {
		return nil, err
	}
	return gen.AbortUpload204Response{}, nil
}
