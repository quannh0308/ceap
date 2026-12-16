package access_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

type inner struct {
	gen.StrictServerInterface
	calls []string
}

func (s *inner) GetDataBrain(_ context.Context, req gen.GetDataBrainRequestObject) (gen.GetDataBrainResponseObject, error) {
	s.calls = append(s.calls, "GetDataBrain "+req.Id)
	return gen.GetDataBrain200JSONResponse{}, nil
}

func (s *inner) PutDataBrief(_ context.Context, req gen.PutDataBriefRequestObject) (gen.PutDataBriefResponseObject, error) {
	s.calls = append(s.calls, "PutDataBrief "+req.Id)
	return gen.PutDataBrief200JSONResponse{}, nil
}

func (s *inner) PostDatasets(_ context.Context, req gen.PostDatasetsRequestObject) (gen.PostDatasetsResponseObject, error) {
	s.calls = append(s.calls, "PostDatasets "+req.Body.Id)
	return gen.PostDatasets201JSONResponse{}, nil
}

func (s *inner) GetAnswerPage(_ context.Context, _ gen.GetAnswerPageRequestObject) (gen.GetAnswerPageResponseObject, error) {
	s.calls = append(s.calls, "GetAnswerPage")
	return gen.GetAnswerPage200TexthtmlResponse{}, nil
}

type personKey struct{}

func as(person string) context.Context {
	return context.WithValue(context.Background(), personKey{}, person)
}

func readPerson(ctx context.Context) string {
	p, _ := ctx.Value(personKey{}).(string)
	return p
}

type rig struct {
	mem   *orgtest.Mem
	inner *inner
	guard access.Guarded
	log   *bytes.Buffer
}

func newRig(mode org.Mode) *rig {
	m, d := exampleDecider(nil)
	m.Enforce = mode
	m.Give("care", "u_care", org.Admin)
	buf := &bytes.Buffer{}
	in := &inner{}
	g := access.Wrap(in, access.Config{Decider: d, Owners: m, Person: readPerson, Log: slog.New(slog.NewJSONHandler(buf, nil))})
	return &rig{mem: m, inner: in, guard: g, log: buf}
}

func TestEveryServerMethodHasADeclaration(t *testing.T) {
	methods := reflect.TypeFor[gen.StrictServerInterface]()
	if methods.NumMethod() != len(access.Rows) {
		t.Errorf("%d server methods, %d declarations", methods.NumMethod(), len(access.Rows))
	}
	var public []string
	for i := range methods.NumMethod() {
		name := methods.Method(i).Name
		row, ok := access.Rows[name]
		if !ok {
			t.Errorf("%s has no declaration", name)
		}
		if row.Object == "public" {
			public = append(public, row.Operation)
		}
	}
	if strings.Join(public, ",") != "getAnswerPage,postResults" {
		t.Errorf("public operations: %v", public)
	}
}

func TestModeOnRefusesOutsideReachWith404AndInsideWith403(t *testing.T) {
	r := newRig(org.ModeOn)
	_, err := r.guard.GetDataBrain(as("tuan"), gen.GetDataBrainRequestObject{Id: "paysim"})
	if !errors.Is(err, org.ErrNotFound) {
		t.Errorf("Orders scientist on paysim: %v", err)
	}
	var forbidden *org.ForbiddenError
	_, err = r.guard.PutDataBrief(as("khoa"), gen.PutDataBriefRequestObject{Id: "olist_order_reviews"})
	if !errors.As(err, &forbidden) || forbidden.Error() != "needs build on Customer care" {
		t.Errorf("Retail viewer writes a brief: %v", err)
	}
	if _, err := r.guard.GetDataBrain(as("khoa"), gen.GetDataBrainRequestObject{Id: "olist_order_reviews"}); err != nil {
		t.Errorf("Retail viewer reads: %v", err)
	}
	if _, err := r.guard.GetDataBrain(as(""), gen.GetDataBrainRequestObject{Id: "olist_order_reviews"}); !errors.Is(err, org.ErrNoPerson) {
		t.Errorf("no person: %v", err)
	}
	if got := strings.Join(r.inner.calls, ";"); got != "GetDataBrain olist_order_reviews" {
		t.Errorf("inner calls: %s", got)
	}
	if !strings.Contains(r.log.String(), `"msg":"access_denied","operation":"GetDataBrain","person":"tuan","object":"dataset:paysim","right":"read","status":404`) {
		t.Errorf("log: %s", r.log.String())
	}
}

func TestModeLogAnswersAsOffAndLogsTheShadowRefusal(t *testing.T) {
	r := newRig(org.ModeLog)
	if _, err := r.guard.GetDataBrain(as("tuan"), gen.GetDataBrainRequestObject{Id: "paysim"}); err != nil {
		t.Fatal(err)
	}
	if len(r.inner.calls) != 1 {
		t.Errorf("inner calls: %v", r.inner.calls)
	}
	if !strings.Contains(r.log.String(), `"msg":"access_denied_shadow","operation":"GetDataBrain","person":"tuan","object":"dataset:paysim","right":"read","status":404`) {
		t.Errorf("log: %s", r.log.String())
	}
}

func TestModeOffDecidesNothing(t *testing.T) {
	r := newRig(org.ModeOff)
	if _, err := r.guard.GetDataBrain(as(""), gen.GetDataBrainRequestObject{Id: "paysim"}); err != nil || r.log.Len() != 0 {
		t.Errorf("off: %v %s", err, r.log.String())
	}
	bare := access.Wrap(&inner{}, access.Config{})
	if _, err := bare.GetDataBrain(context.Background(), gen.GetDataBrainRequestObject{Id: "paysim"}); err != nil {
		t.Errorf("no decider: %v", err)
	}
}

func TestPublicOperationsNeedNoPerson(t *testing.T) {
	r := newRig(org.ModeOn)
	if _, err := r.guard.GetAnswerPage(context.Background(), gen.GetAnswerPageRequestObject{}); err != nil {
		t.Errorf("answer page: %v", err)
	}
}

func TestAReadErrorRefusesInModeOnAndPassesInModeLog(t *testing.T) {
	for _, mode := range []org.Mode{org.ModeOn, org.ModeLog} {
		r := newRig(mode)
		r.mem.Enforce = mode
		_, _ = r.guard.GetDataBrain(as("linh"), gen.GetDataBrainRequestObject{Id: "warm-up"})
		r.mem.Fail = errors.New("table down")
		_, err := r.guard.GetDataBrain(as("linh"), gen.GetDataBrainRequestObject{Id: "paysim"})
		if (err != nil) != (mode == org.ModeOn) {
			t.Errorf("%s: %v", mode, err)
		}
	}
}
