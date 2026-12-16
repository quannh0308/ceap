package bus

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
)

type fakeEvents struct {
	in  *eventbridge.PutEventsInput
	out *eventbridge.PutEventsOutput
	err error
}

func (f *fakeEvents) PutEvents(_ context.Context, in *eventbridge.PutEventsInput, _ ...func(*eventbridge.Options)) (*eventbridge.PutEventsOutput, error) {
	f.in = in
	if f.out == nil {
		f.out = &eventbridge.PutEventsOutput{}
	}
	return f.out, f.err
}

func TestPublishSendsOneEntryToTheBus(t *testing.T) {
	fake := &fakeEvents{}
	if err := NewPublisher(fake, "ceap-dev").Publish(context.Background(), "RunStarted", map[string]string{"runId": "r1"}); err != nil {
		t.Fatal(err)
	}
	e := fake.in.Entries[0]
	got := []string{aws.ToString(e.Source), aws.ToString(e.DetailType), aws.ToString(e.EventBusName), aws.ToString(e.Detail)}
	want := []string{"ceap", "RunStarted", "ceap-dev", `{"runId":"r1"}`}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry = %v, want %v", got, want)
		}
	}
}

func TestPublishErrors(t *testing.T) {
	failed := &fakeEvents{out: &eventbridge.PutEventsOutput{FailedEntryCount: 1, Entries: []types.PutEventsResultEntry{{ErrorCode: aws.String("InternalFailure")}}}}
	cases := []struct {
		name   string
		fake   *fakeEvents
		detail any
	}{
		{"call fails", &fakeEvents{err: errors.New("boom")}, 1},
		{"entry fails", failed, 1},
		{"detail cannot be encoded", &fakeEvents{}, func() {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := NewPublisher(tc.fake, "b").Publish(context.Background(), "X", tc.detail)
			if err == nil || (tc.name != "detail cannot be encoded" && !errors.Is(err, ErrNotSent)) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
