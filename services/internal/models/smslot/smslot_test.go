package smslot

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"
	sqtypes "github.com/aws/aws-sdk-go-v2/service/servicequotas/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type fakeQuotas map[string]float64

func (f fakeQuotas) GetServiceQuota(_ context.Context, in *servicequotas.GetServiceQuotaInput, _ ...func(*servicequotas.Options)) (*servicequotas.GetServiceQuotaOutput, error) {
	v, ok := f[aws.ToString(in.QuotaCode)]
	if !ok {
		return nil, errors.New("no such quota")
	}
	return &servicequotas.GetServiceQuotaOutput{Quota: &sqtypes.ServiceQuota{Value: aws.Float64(v)}}, nil
}

func (f fakeQuotas) ListServiceQuotas(context.Context, *servicequotas.ListServiceQuotasInput, ...func(*servicequotas.Options)) (*servicequotas.ListServiceQuotasOutput, error) {
	return &servicequotas.ListServiceQuotasOutput{Quotas: []sqtypes.ServiceQuota{{QuotaName: aws.String("ml.p3.2xlarge for training job usage"), QuotaCode: aws.String("L-P3")}}}, nil
}

type leases struct {
	mu   sync.Mutex
	held map[string]string
}

func (l *leases) TakeSageMakerSlot(_ context.Context, sl mr.SageMakerSlot) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := sl.Pool + "#" + string(rune('0'+sl.N))
	if h, ok := l.held[key]; ok && h != sl.Holder {
		return mr.ErrSlotTaken
	}
	l.held[key] = sl.Holder
	return nil
}

func (l *leases) ReleaseSageMakerSlot(_ context.Context, pool string, n int, holder string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := pool + "#" + string(rune('0'+n))
	if l.held[key] == holder {
		delete(l.held, key)
	}
	return nil
}

func TestAQuotaOfZeroIsRefusedBeforeSpendNamingTheQuota(t *testing.T) {
	q := fakeQuotas{"L-B6D80D9C": 0, "L-DE07CBDF": 0}
	_, err := PickCapacity(context.Background(), q, []string{"ml.g5.xlarge"}, true)
	if !errors.Is(err, ErrNoQuota) || !strings.Contains(err.Error(), "ml.g5.xlarge for training job usage is 0; ask for 1") {
		t.Fatalf("want a refusal naming the quota, got %v", err)
	}
}

func TestSpotIsTakenWhenItsQuotaIsAboveZeroElseOnDemandElseTheNextType(t *testing.T) {
	q := fakeQuotas{"L-B6D80D9C": 1, "L-DE07CBDF": 1}
	if c, err := PickCapacity(context.Background(), q, []string{"ml.g5.xlarge"}, true); err != nil || !c.Spot || c.Pool != "ml.g5.xlarge:spot" {
		t.Fatalf("want spot, got %+v %v", c, err)
	}
	q["L-DE07CBDF"] = 0
	if c, err := PickCapacity(context.Background(), q, []string{"ml.g5.xlarge"}, true); err != nil || c.Spot || c.Limit != 1 {
		t.Fatalf("want on demand, got %+v %v", c, err)
	}
	q["L-B6D80D9C"], q["L-CCE2AFA6"] = 0, 15
	if c, err := PickCapacity(context.Background(), q, []string{"ml.g5.xlarge", "ml.m5.xlarge"}, false); err != nil || c.Instance != "ml.m5.xlarge" || c.Limit != 15 {
		t.Fatalf("want the next type, got %+v %v", c, err)
	}
}

func TestATypeWithNoKnownCodeIsFoundByItsQuotaName(t *testing.T) {
	q := fakeQuotas{"L-P3": 2}
	if n, err := ReadLimit(context.Background(), q, Pool("ml.p3.2xlarge", false)); err != nil || n != 2 {
		t.Fatalf("want 2, got %d %v", n, err)
	}
}

func TestTwoRunsAtOnceWaitOnOneSlot(t *testing.T) {
	l := &leases{held: map[string]string{}}
	ctx, until := context.Background(), time.Now().Add(time.Hour)
	if n, err := Take(ctx, l, "ml.g5.xlarge:spot", 1, "run-a/finetune", until); err != nil || n != 1 {
		t.Fatalf("the first run takes slot 1, got %d %v", n, err)
	}
	if _, err := Take(ctx, l, "ml.g5.xlarge:spot", 1, "run-b/finetune", until); !errors.Is(err, ErrFull) {
		t.Fatalf("the second run waits, got %v", err)
	}
	if err := Release(ctx, l, "ml.g5.xlarge:spot", 1, "run-a/finetune"); err != nil {
		t.Fatal(err)
	}
	if n, err := Take(ctx, l, "ml.g5.xlarge:spot", 1, "run-b/finetune", until); err != nil || n != 1 {
		t.Fatalf("the second run takes the freed slot, got %d %v", n, err)
	}
	if _, err := Take(ctx, l, "ml.g5.xlarge:spot", 0, "run-c/finetune", until); !errors.Is(err, ErrNoQuota) {
		t.Fatalf("a pool with no quota is refused, got %v", err)
	}
}
