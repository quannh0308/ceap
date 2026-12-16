package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type fakeChecker struct {
	got gen.Payment
	err error
}

func (f *fakeChecker) CheckPayment(_ context.Context, _ string, p gen.Payment) (gen.CheckDecision, error) {
	f.got = p
	id := "A-1"
	return gen.CheckDecision{Decision: gen.Hold, Score: 0.94, ModelVersion: 2, ActionId: &id, Reason: "score_above_threshold"}, f.err
}

const paymentBody = `{"transactionId":"T-1","nameOrig":"C-1","type":"TRANSFER","amount":181000,"oldbalanceOrg":181000,` +
	`"newbalanceOrig":0,"oldbalanceDest":0,"newbalanceDest":0,"step":1}`

func TestPostProgramCheck(t *testing.T) {
	checker := &fakeChecker{}
	code, body := serve(t, Deps{Checker: checker}, http.MethodPost, "/programs/fraud-check/check", paymentBody)
	if code != http.StatusOK || body["decision"] != "hold" || body["actionId"] != "A-1" || checker.got.Amount != 181000 {
		t.Fatalf("status %d body %v", code, body)
	}
	if code, _ := serve(t, Deps{}, http.MethodPost, "/programs/fraud-check/check", paymentBody); code != http.StatusNotFound {
		t.Fatalf("without a checker status = %d", code)
	}
	checker.err = errors.New("boom")
	if code, _ := serve(t, Deps{Checker: checker}, http.MethodPost, "/programs/fraud-check/check", paymentBody); code != http.StatusInternalServerError {
		t.Fatalf("failing checker status = %d", code)
	}
}

func TestPostProgramCheckNamesTheBadField(t *testing.T) {
	tests := []struct{ field, body string }{
		{"transactionId", strings.Replace(paymentBody, `"T-1"`, `""`, 1)},
		{"nameOrig", strings.Replace(paymentBody, `"C-1"`, `""`, 1)},
		{"type", strings.Replace(paymentBody, `"TRANSFER"`, `"GIFT"`, 1)},
		{"amount", strings.Replace(paymentBody, `"amount":181000`, `"amount":-1`, 1)},
		{"step", strings.Replace(paymentBody, `"step":1`, `"step":-1`, 1)},
		{"body", `{"amount":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			code, body := serve(t, Deps{Checker: &fakeChecker{}}, http.MethodPost, "/programs/fraud-check/check", tt.body)
			details, _ := body["details"].([]any)
			if code != http.StatusBadRequest || len(details) != 1 || details[0].(map[string]any)["field"] != tt.field {
				t.Fatalf("status %d body %v", code, body)
			}
		})
	}
}
