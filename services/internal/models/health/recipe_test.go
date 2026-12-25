package health

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestJudgeHoldsAFlagTwoVersions(t *testing.T) {
	if s, _ := Judge(100, nil, nil, nil); s != NotMonitored {
		t.Fatal(s)
	}
	if s, r := Judge(900, []string{"drift:text"}, nil, nil); s != Watch || !strings.Contains(r, "this data version only") {
		t.Fatal(s, r)
	}
	if s, _ := Judge(900, []string{"drift:text"}, []string{"drift:text"}, nil); s != Attention {
		t.Fatal(s)
	}
	if s, _ := Judge(900, nil, nil, []Feature{{State: Watch}}); s != Watch {
		t.Fatal(s)
	}
	if s, _ := Judge(900, nil, []string{"drift:x"}, nil); s != Healthy {
		t.Fatal(s)
	}
}

type memHealth struct {
	items []map[string]types.AttributeValue
}

func (m *memHealth) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	m.items = append(m.items, in.Item)
	return &dynamodb.PutItemOutput{}, nil
}

func (m *memHealth) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	pk := in.ExpressionAttributeValues[":p"].(*types.AttributeValueMemberS).Value
	hi := in.ExpressionAttributeValues[":b"].(*types.AttributeValueMemberS).Value
	var out []map[string]types.AttributeValue
	for i := len(m.items) - 1; i >= 0; i-- {
		it := m.items[i]
		if it["pk"].(*types.AttributeValueMemberS).Value == pk && it["sk"].(*types.AttributeValueMemberS).Value <= hi {
			out = append(out, it)
		}
	}
	return &dynamodb.QueryOutput{Items: out}, nil
}

func TestPutAndPreviousUseTheMonitorJobsKey(t *testing.T) {
	db := &memHealth{}
	ctx := context.Background()
	for _, v := range []int{3, 5} {
		if err := Put(ctx, db, "t", &Record{Ref: "any-ref", DataVersion: v, State: Healthy, Flags: []string{"v" + string(rune('0'+v))}}); err != nil {
			t.Fatal(err)
		}
	}
	if db.items[0]["pk"].(*types.AttributeValueMemberS).Value != "HEALTH#any-ref" || db.items[0]["sk"].(*types.AttributeValueMemberS).Value != "T#000003" {
		t.Fatalf("key %v", db.items[0])
	}
	var back Record
	if err := json.Unmarshal([]byte(db.items[1]["body"].(*types.AttributeValueMemberS).Value), &back); err != nil || back.DataVersion != 5 {
		t.Fatal(back, err)
	}
	p, err := Previous(ctx, db, "t", "any-ref", 5)
	if err != nil || p == nil || p.DataVersion != 3 {
		t.Fatalf("previous of 5 is %+v (%v)", p, err)
	}
	if p, _ := Previous(ctx, db, "t", "any-ref", 3); p != nil {
		t.Fatalf("previous of 3 is %+v", p)
	}
}
