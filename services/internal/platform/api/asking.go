package api

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

const (
	AskingReason = "CEAP is asking the questions of this data now. This takes under a minute; the page updates by itself."
	askingPrefix = "ASKING#"
	askingFor    = 3 * time.Minute
	askingStatus = "asking"
)

// AskLater runs a family's question engine in the background, so a read never waits past the API Gateway limit.
type AskLater interface {
	AskFamilyLater(ctx context.Context, familyID string) error
}

type askFamilyEvent struct {
	AskFamily string `json:"askFamily"`
}

type askingMark struct {
	At    time.Time `json:"at"`
	Error string    `json:"error,omitempty"`
}

type askingNowKey struct{}

func askingNow(ctx context.Context) bool {
	v, _ := ctx.Value(askingNowKey{}).(bool)
	return v
}

func (m LambdaMiner) AskFamilyLater(ctx context.Context, familyID string) error {
	body, err := json.Marshal(askFamilyEvent{AskFamily: familyID})
	if err != nil {
		return fmt.Errorf("encode the ask event of %s: %w", familyID, err)
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start asking the questions of %s: %w", familyID, err)
	}
	return nil
}

func askingKey(in askInput) (pk, sk string) {
	pk, sk = askedKey(in.p, in.role)
	return askingPrefix + pk, sk
}

// askLater starts one background run per cube and role and says it runs. A run that failed in the last minutes says
// why instead of starting again at once.
func (s *Server) askLater(ctx context.Context, in askInput) (string, error) {
	pk, sk := askingKey(in)
	body, ok, err := s.deps.Home.Blobs.GetBlob(ctx, pk, sk)
	if err != nil {
		return "", err
	}
	var mark askingMark
	if ok && json.Unmarshal(body, &mark) == nil && s.deps.Now().Sub(mark.At) < askingFor {
		if mark.Error != "" {
			return "the questions could not be asked: " + mark.Error, nil
		}
		return AskingReason, nil
	}
	if err := s.putAskingMark(ctx, in, ""); err != nil {
		return "", err
	}
	if err := s.deps.AskLater.AskFamilyLater(ctx, in.f.ID); err != nil {
		return "", err
	}
	return AskingReason, nil
}

func (s *Server) putAskingMark(ctx context.Context, in askInput, failure string) error {
	body, err := json.Marshal(askingMark{At: s.deps.Now().UTC(), Error: failure})
	if err != nil {
		return fmt.Errorf("encode the asking mark of %s: %w", in.f.ID, err)
	}
	pk, sk := askingKey(in)
	return s.deps.Home.Blobs.PutBlob(ctx, pk, sk, body, s.deps.Now())
}

// AskFamily runs the family's question engine in the background and stores the run; a failed run is kept on the
// asking mark for the next read.
func (s *Server) AskFamily(ctx context.Context, id string) error {
	finish := sync.OnceFunc(s.timeStep(ctx, id, timeline.StepQuestions))
	defer finish()
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return err
	}
	if s.deps.Home.Blobs == nil {
		return ErrBriefStoreMissing
	}
	_, _, _, err = s.familyAsked(context.WithValue(ctx, askingNowKey{}, true), f)
	if err == nil {
		s.refreshAfter(ctx, f.ID, finish)
	}
	return err
}
