package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/need"
	"github.com/quannh0308/ceap/services/internal/result"
)

const KindDataRequest = "data_request"

var ErrOwnerUnreachable = errors.New("the data owner's webhook did not accept the request")

type OwnerStore interface {
	GetOwner(ctx context.Context, datasetID string) (need.Owner, error)
	PutOwner(ctx context.Context, datasetID string, o need.Owner) error
}

type OwnerSecrets interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
	PutSecret(ctx context.Context, name string, value []byte) error
}

type OwnerWebhook interface {
	PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error)
}

type RequestFiles interface {
	PutNew(ctx context.Context, key, contentType string, body []byte) (bool, error)
}

type NeedSender struct {
	Owners  OwnerStore
	Secrets OwnerSecrets
	Webhook OwnerWebhook
	Files   RequestFiles
}

func (s *Server) SetDataOwner(ctx context.Context, req gen.SetDataOwnerRequestObject) (gen.SetDataOwnerResponseObject, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "body", Reason: "is required"}
	}
	if s.deps.Sender.Owners == nil {
		return nil, ErrNeedsStoreMissing
	}
	d, err := dataset.ReadDataset(ctx, s.deps.Datasets, req.Id)
	if err != nil {
		return nil, err
	}
	o := need.Owner{Channel: string(req.Body.Channel), URL: readText(req.Body.Url)}
	if err := need.CheckOwner(o); err != nil {
		return nil, err
	}
	if err := s.storeOwnerSecret(ctx, d.ID, &o, readText(req.Body.Secret)); err != nil {
		return nil, err
	}
	if err := s.deps.Sender.Owners.PutOwner(ctx, d.ID, o); err != nil {
		return nil, err
	}
	if err := s.writeNeedAudit(ctx, person, "dataset.owner."+o.Channel, d.ID); err != nil {
		return nil, err
	}
	out := gen.DataOwner{Channel: gen.DataOwnerChannel(o.Channel), Signed: o.SecretName != ""}
	if o.URL != "" {
		out.Url = &o.URL
	}
	return gen.SetDataOwner200JSONResponse(out), nil
}

func (s *Server) storeOwnerSecret(ctx context.Context, datasetID string, o *need.Owner, secret string) error {
	if o.Channel != need.ChannelWebhook || secret == "" {
		return nil
	}
	o.SecretName = need.OwnerSecretName(s.cfg.Stage, datasetID)
	return s.deps.Sender.Secrets.PutSecret(ctx, o.SecretName, []byte(secret))
}

func (s *Server) deliverRequest(ctx context.Context, datasetID string, n need.Need, now time.Time) (string, error) {
	if s.deps.Sender.Owners == nil {
		return need.ChannelCopy, nil
	}
	o, err := s.deps.Sender.Owners.GetOwner(ctx, datasetID)
	if err != nil || o.Channel == need.ChannelCopy {
		return need.ChannelCopy, err
	}
	expires := now.AddDate(0, 0, need.ReceiptDays)
	token := result.SignToken(s.deps.Results.Key, need.TokenRun(datasetID), n.ID, expires)
	body, err := need.EncodeRequestRow(need.BuildRequestRow(n, datasetID, "/data/"+datasetID, token, expires))
	if err != nil {
		return "", err
	}
	if o.Channel == need.ChannelHandOff {
		_, err := s.deps.Sender.Files.PutNew(ctx, need.RequestFileKey(datasetID, n.ID), "application/x-ndjson", body)
		return o.Channel, err
	}
	return o.Channel, s.postOwnerWebhook(ctx, o, body)
}

func (s *Server) postOwnerWebhook(ctx context.Context, o need.Owner, body []byte) error {
	var secret []byte
	if o.SecretName != "" {
		var err error
		if secret, err = s.deps.Sender.Secrets.GetSecret(ctx, o.SecretName); err != nil {
			return err
		}
	}
	code, err := s.deps.Sender.Webhook.PostWebhook(ctx, o.URL, secret, body)
	if err != nil || code >= http.StatusMultipleChoices {
		return fmt.Errorf("post the data request (status %d): %w", code, ErrOwnerUnreachable)
	}
	return nil
}

func (s *Server) captureDataRequest(ctx context.Context, in result.Input) (gen.PostResultsResponseObject, error) {
	if s.deps.Needs == nil {
		return nil, ErrNeedsStoreMissing
	}
	deps := s.buildResultDeps()
	claims, err := result.VerifyToken(deps.Key, in.Token, deps.Now())
	if err != nil {
		return nil, err
	}
	datasetID, err := need.ReadTokenTarget(claims.RunID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", result.ErrInvalidToken, err)
	}
	_, needs, err := s.findNeeds(ctx, datasetID)
	if err != nil {
		return nil, err
	}
	n, ok := pickNeed(needs, claims.ActionID)
	if !ok {
		return nil, fmt.Errorf("token for need %s: %w", claims.ActionID, result.ErrInvalidToken)
	}
	r, err := need.AnswerRequest(n, in.Answer, "owner", deps.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", result.ErrBadResult, err)
	}
	if err := s.deps.Needs.PutRequest(ctx, datasetID, r); err != nil {
		return nil, err
	}
	return gen.PostResults201JSONResponse{ResultId: "REQUEST#" + n.ID, ActionId: n.ID}, nil
}

func pickNeed(needs []need.Need, id string) (need.Need, bool) {
	for i := range needs {
		if needs[i].ID == id {
			return needs[i], true
		}
	}
	return need.Need{}, false
}
