package appkit

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type memTable struct {
	mu    sync.Mutex
	items map[string]map[string]types.AttributeValue
	fail  error
}

func newMemTable() *memTable {
	return &memTable{items: map[string]map[string]types.AttributeValue{}}
}

func readS(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}

func readN(item map[string]types.AttributeValue, name string) int64 {
	v, ok := item[name].(*types.AttributeValueMemberN)
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(v.Value, 10, 64)
	return n
}

func claimable(old, vals map[string]types.AttributeValue) bool {
	if old == nil || readN(old, "expiresAt") < readN(vals, ":now") {
		return true
	}
	return readS(old, "status") == keyBusy && readN(old, "startedAt") < readN(vals, ":stale")
}

func (m *memTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	key := readS(in.Item, "key")
	if in.ConditionExpression != nil && !claimable(m.items[key], in.ExpressionAttributeValues) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	m.items[key] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func (m *memTable) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &dynamodb.GetItemOutput{Item: m.items[readS(in.Key, "key")]}, nil
}

func (m *memTable) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := readS(in.Key, "key")
	if readS(m.items[key], "status") != keyBusy {
		return nil, &types.ConditionalCheckFailedException{}
	}
	delete(m.items, key)
	return &dynamodb.DeleteItemOutput{}, nil
}

var t0 = time.Unix(1_800_000_000, 0)

func sentReply(t testing.TB) app.ChannelReply {
	r, err := SentReply(map[string]string{"ts": "1"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestActOnceReturnsTheStoredResultForASeenKey(t *testing.T) {
	keys := DynamoKeys{Client: newMemTable(), Table: "ceap-dev-app-slack-ask-keys"}
	calls := 0
	act := func() (app.ChannelReply, error) { calls++; return sentReply(t), nil }
	first, err := ActOnce(context.Background(), keys, t0, "ceap:a:1", act)
	if err != nil || first.Status != app.StatusSent {
		t.Fatalf("first %+v %v", first, err)
	}
	again, err := ActOnce(context.Background(), keys, t0.Add(time.Hour), "ceap:a:1", act)
	if err != nil || again.Status != app.StatusSent || string(again.Result) != string(first.Result) || calls != 1 {
		t.Fatalf("again %+v calls %d %v", again, calls, err)
	}
	if _, err := ActOnce(context.Background(), keys, t0.Add(KeyTTL+time.Second), "ceap:a:1", act); err != nil || calls != 2 {
		t.Fatalf("after the retry window: calls %d %v", calls, err)
	}
}

func TestActOnceAnswersInProgressUntilTheKeyIsStale(t *testing.T) {
	table := newMemTable()
	keys := DynamoKeys{Client: table, Table: "k"}
	if _, claimed, err := keys.Claim(context.Background(), "ceap:a:1", t0); !claimed || err != nil {
		t.Fatalf("claim %v %v", claimed, err)
	}
	calls := 0
	act := func() (app.ChannelReply, error) { calls++; return sentReply(t), nil }
	busy, err := ActOnce(context.Background(), keys, t0.Add(time.Minute), "ceap:a:1", act)
	if err != nil || busy.Status != app.StatusBusy || calls != 0 {
		t.Fatalf("busy %+v calls %d %v", busy, calls, err)
	}
	stale, err := ActOnce(context.Background(), keys, t0.Add(StaleAfter+time.Second), "ceap:a:1", act)
	if err != nil || stale.Status != app.StatusSent || calls != 1 {
		t.Fatalf("stale %+v calls %d %v", stale, calls, err)
	}
}

func TestActOnceReleasesTheKeyOnATransientFailure(t *testing.T) {
	keys := DynamoKeys{Client: newMemTable(), Table: "k"}
	fail := func() (app.ChannelReply, error) { return app.ChannelReply{}, app.ErrTransient }
	if _, err := ActOnce(context.Background(), keys, t0, "ceap:a:1", fail); !errors.Is(err, app.ErrTransient) {
		t.Fatalf("err %v", err)
	}
	reply, err := ActOnce(context.Background(), keys, t0, "ceap:a:1", func() (app.ChannelReply, error) { return sentReply(t), nil })
	if err != nil || reply.Status != app.StatusSent {
		t.Fatalf("retry %+v %v", reply, err)
	}
}

func TestActOnceNeverActsWithoutAKeyRecord(t *testing.T) {
	table := newMemTable()
	table.fail = errors.New("table unavailable")
	acted := false
	_, err := ActOnce(context.Background(), DynamoKeys{Client: table, Table: "k"}, t0, "ceap:a:1", func() (app.ChannelReply, error) {
		acted = true
		return sentReply(t), nil
	})
	if err == nil || acted {
		t.Fatalf("acted %v err %v", acted, err)
	}
}

func TestHandleEventUsesTheBodyKeyThenTheHeader(t *testing.T) {
	var acted []string
	h := newHandler(&acted)
	h.Keys, h.Now = DynamoKeys{Client: newMemTable(), Table: "k"}, func() time.Time { return t0 }
	req := app.ChannelRequest{Contract: 1, ActionID: "a1", Kind: "ask", IdempotencyKey: "ceap:a1:1"}
	for range 2 {
		if reply, err := h.HandleEvent(context.Background(), signedEvent("k", req)); err != nil || reply.Status != app.StatusSent {
			t.Fatalf("reply %+v %v", reply, err)
		}
	}
	req.IdempotencyKey = ""
	ev := signedEvent("k", req)
	ev.Headers[app.KeyHeader] = "ceap:a1:2"
	if _, err := h.HandleEvent(context.Background(), ev); err != nil || len(acted) != 2 {
		t.Fatalf("acted %v %v", acted, err)
	}
	if resolveKey(req, signedEvent("k", req)) != "ceap:a1:1" {
		t.Fatal("no key falls back to the action's first key")
	}
}

func TestAtMostOneOutsideCallPerKey(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		keys := DynamoKeys{Client: newMemTable(), Table: "k"}
		outcomes := rapid.SliceOfN(rapid.Bool(), 1, 12).Draw(t, "succeeds")
		var effects atomic.Int32
		var wg sync.WaitGroup
		for _, ok := range outcomes {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = ActOnce(context.Background(), keys, t0, "ceap:a:1", func() (app.ChannelReply, error) {
					if !ok {
						return app.ChannelReply{}, app.ErrTransient
					}
					effects.Add(1)
					return SentReply(map[string]string{"ts": "1"})
				})
			}()
		}
		wg.Wait()
		if effects.Load() > 1 {
			t.Fatalf("outside service called %d times", effects.Load())
		}
	})
}
