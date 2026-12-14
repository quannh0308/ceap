package api

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/dataset"
)

func TestConvertQuestionsKeepsChartsAndReads(t *testing.T) {
	r := business.Result{Probes: 3, Reads: []business.Read{{Dataset: "orders", Version: 2}},
		Questions: []business.Fact{{Kind: "skew", Question: "Q", Chart: []business.Bar{{Label: "a", Value: 2}}}, {Kind: "outlier"}}}
	out := convertQuestions("orders", r)
	if out.Probes != 3 || len(out.Reads) != 1 || out.Reads[0].Version != 2 || len(out.Questions) != 2 || out.Questions[0].Chart[0].Value != 2 || out.Questions[1].Chart == nil {
		t.Fatalf("out = %+v", out)
	}
}

func TestListDatasetQuestionsRejectsBadIds(t *testing.T) {
	s := &Server{}
	_, err := s.ListDatasetQuestions(context.Background(), gen.ListDatasetQuestionsRequestObject{Id: "Bad Id"})
	var field *dataset.FieldError
	if !errors.As(err, &field) && !errors.Is(err, dataset.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}
