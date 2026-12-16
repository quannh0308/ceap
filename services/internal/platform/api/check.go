package api

import (
	"context"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var paymentTypes = []gen.PaymentType{gen.PAYMENT, gen.TRANSFER, gen.CASHOUT, gen.DEBIT, gen.CASHIN}

type PaymentChecker interface {
	CheckPayment(ctx context.Context, programID string, p gen.Payment) (gen.CheckDecision, error)
}

func (s *Server) PostProgramCheck(ctx context.Context, req gen.PostProgramCheckRequestObject) (gen.PostProgramCheckResponseObject, error) {
	if s.deps.Checker == nil {
		return nil, dataset.ErrNotFound
	}
	if err := checkPaymentFields(req.Body); err != nil {
		return nil, err
	}
	d, err := s.deps.Checker.CheckPayment(ctx, req.Id, *req.Body)
	if err != nil {
		return nil, err
	}
	return gen.PostProgramCheck200JSONResponse(d), nil
}

func checkPaymentFields(p *gen.Payment) error {
	switch {
	case p == nil:
		return &dataset.FieldError{Field: "body", Reason: "is required"}
	case p.TransactionId == "" || len(p.TransactionId) > 128:
		return &dataset.FieldError{Field: "transactionId", Reason: "must be 1 to 128 characters"}
	case p.NameOrig == "" || len(p.NameOrig) > 64:
		return &dataset.FieldError{Field: "nameOrig", Reason: "must be 1 to 64 characters"}
	case !slices.Contains(paymentTypes, p.Type):
		return &dataset.FieldError{Field: "type", Reason: "must be PAYMENT, TRANSFER, CASH_OUT, DEBIT or CASH_IN"}
	case p.Amount < 0:
		return &dataset.FieldError{Field: "amount", Reason: "must be 0 or more"}
	case p.Step < 0:
		return &dataset.FieldError{Field: "step", Reason: "must be 0 or more"}
	}
	return nil
}
