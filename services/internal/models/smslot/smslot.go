// Package smslot holds CEAP's SageMaker jobs of one instance type and capacity type to the account's quota: it reads
// the quota, refuses a type whose quota is 0 before any spend, and leases one numbered slot per running job.
package smslot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const (
	ServiceCode  = "sagemaker"
	OnDemand     = "ondemand"
	Spot         = "spot"
	LeaseSlack   = 30 * time.Minute
	trainingWord = "training job usage"
)

// QuotaCodes are the Service Quotas codes of the training instance types CEAP picks; any other type is found by name.
var QuotaCodes = map[string]string{
	"ml.m5.xlarge:" + OnDemand:    "L-CCE2AFA6",
	"ml.m5.xlarge:" + Spot:        "L-4CEE6BA6",
	"ml.m5.4xlarge:" + OnDemand:   "L-AFB011B4",
	"ml.m5.4xlarge:" + Spot:       "L-2A6ACFF7",
	"ml.m5.2xlarge:" + OnDemand:   "L-AD0A282D",
	"ml.m5.2xlarge:" + Spot:       "L-4A823FAB",
	"ml.r6i.4xlarge:" + OnDemand:  "L-C6475AE6",
	"ml.r6i.4xlarge:" + Spot:      "L-D9DCC153",
	"ml.r6i.8xlarge:" + OnDemand:  "L-E2C06CE2",
	"ml.r6i.8xlarge:" + Spot:      "L-740B1EB1",
	"ml.r6i.16xlarge:" + OnDemand: "L-240BED68",
	"ml.r6i.16xlarge:" + Spot:     "L-4A354C53",
	"ml.r6i.24xlarge:" + OnDemand: "L-0190812E",
	"ml.r6i.24xlarge:" + Spot:     "L-19321539",
	"ml.r6i.32xlarge:" + OnDemand: "L-ED353621",
	"ml.r6i.32xlarge:" + Spot:     "L-C2F29972",
	"ml.g5.xlarge:" + OnDemand:    "L-B6D80D9C",
	"ml.g5.xlarge:" + Spot:        "L-DE07CBDF",
}

var (
	ErrFull    = errors.New("every SageMaker slot of the pool is held")
	ErrNoQuota = errors.New("the SageMaker quota is 0")
	errUnnamed = errors.New("no quota is named")
)

// Quotas reads one Service Quotas value; the AWS client satisfies it.
type Quotas interface {
	GetServiceQuota(ctx context.Context, in *servicequotas.GetServiceQuotaInput, opts ...func(*servicequotas.Options)) (*servicequotas.GetServiceQuotaOutput, error)
	ListServiceQuotas(ctx context.Context, in *servicequotas.ListServiceQuotasInput, opts ...func(*servicequotas.Options)) (*servicequotas.ListServiceQuotasOutput, error)
}

// Leases is the store of slot leases; the recipe store satisfies it.
type Leases interface {
	TakeSageMakerSlot(ctx context.Context, sl mr.SageMakerSlot) error
	ReleaseSageMakerSlot(ctx context.Context, pool string, n int, holder string) error
}

// Pool names the slots of one instance type and capacity type, as "ml.g5.xlarge:spot".
func Pool(instance string, spot bool) string {
	if spot {
		return instance + ":" + Spot
	}
	return instance + ":" + OnDemand
}

// QuotaName is the Service Quotas name of a training pool, as "ml.g5.xlarge for spot training job usage".
func QuotaName(pool string) string {
	instance, capacity, _ := strings.Cut(pool, ":")
	if capacity == Spot {
		return instance + " for spot " + trainingWord
	}
	return instance + " for " + trainingWord
}

// ReadLimit is how many jobs of a pool the account may run at once.
func ReadLimit(ctx context.Context, q Quotas, pool string) (int, error) {
	code, ok := QuotaCodes[pool]
	if !ok {
		found, err := findCode(ctx, q, QuotaName(pool))
		if errors.Is(err, errUnnamed) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		code = found
	}
	out, err := q.GetServiceQuota(ctx, &servicequotas.GetServiceQuotaInput{ServiceCode: aws.String(ServiceCode), QuotaCode: aws.String(code)})
	if err != nil {
		return 0, fmt.Errorf("read the quota %s: %w", QuotaName(pool), err)
	}
	if out.Quota == nil || out.Quota.Value == nil {
		return 0, nil
	}
	return int(*out.Quota.Value), nil
}

func findCode(ctx context.Context, q Quotas, name string) (string, error) {
	var token *string
	for {
		out, err := q.ListServiceQuotas(ctx, &servicequotas.ListServiceQuotasInput{ServiceCode: aws.String(ServiceCode), NextToken: token})
		if err != nil {
			return "", fmt.Errorf("find the quota %s: %w", name, err)
		}
		for i := range out.Quotas {
			if aws.ToString(out.Quotas[i].QuotaName) == name {
				return aws.ToString(out.Quotas[i].QuotaCode), nil
			}
		}
		if out.NextToken == nil {
			return "", fmt.Errorf("%w %s", errUnnamed, name)
		}
		token = out.NextToken
	}
}

// Capacity is the pool a job runs in and its limit: spot when its quota is above 0, else on demand.
type Capacity struct {
	Instance string `json:"instance"`
	Spot     bool   `json:"spot"`
	Pool     string `json:"pool"`
	Limit    int    `json:"limit"`
}

// PickCapacity reads both quotas of each instance type in order and takes the first type with any; it refuses
// before spend, naming the quota to ask for, when every type's quotas are 0.
func PickCapacity(ctx context.Context, q Quotas, instances []string, spot bool) (Capacity, error) {
	for _, instance := range instances {
		if spot {
			n, err := ReadLimit(ctx, q, Pool(instance, true))
			if err == nil && n > 0 {
				return Capacity{Instance: instance, Spot: true, Pool: Pool(instance, true), Limit: n}, nil
			}
		}
		n, err := ReadLimit(ctx, q, Pool(instance, false))
		if err != nil {
			return Capacity{}, err
		}
		if n > 0 {
			return Capacity{Instance: instance, Pool: Pool(instance, false), Limit: n}, nil
		}
	}
	if len(instances) == 0 {
		return Capacity{}, fmt.Errorf("%w: no instance type was asked for", ErrNoQuota)
	}
	return Capacity{}, fmt.Errorf("%w: %s is 0; ask for 1", ErrNoQuota, QuotaName(Pool(instances[0], false)))
}

// Take leases the first free slot of a pool until a time and returns its number; ErrFull when all are held.
func Take(ctx context.Context, l Leases, pool string, limit int, holder string, until time.Time) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: %s", ErrNoQuota, QuotaName(pool))
	}
	for n := 1; n <= limit; n++ {
		err := l.TakeSageMakerSlot(ctx, mr.SageMakerSlot{Pool: pool, N: n, Holder: holder, Until: until})
		if err == nil {
			return n, nil
		}
		if !errors.Is(err, mr.ErrSlotTaken) {
			return 0, err
		}
	}
	return 0, ErrFull
}

// Release ends a holder's lease of slot n; a lease another holder took over is left alone.
func Release(ctx context.Context, l Leases, pool string, n int, holder string) error {
	return l.ReleaseSageMakerSlot(ctx, pool, n, holder)
}
