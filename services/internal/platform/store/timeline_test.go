package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestTimelineBeginKeepsTheFirstStartAndFinishTheLatestEnd(t *testing.T) {
	db := newMemoryTable()
	s := NewTimeline(db, "t")
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 10, 0, 0, 250_000_000, time.UTC)
	if err := s.Begin(ctx, "taxi", 3, "cube", "sweep", at); err != nil {
		t.Fatal(err)
	}
	u := db.update
	if got := readS(u.Key, "sk"); got != "VERSION#000003#cube" || readS(u.Key, "pk") != "TIMELINE#taxi" {
		t.Fatalf("key %v", u.Key)
	}
	if !strings.Contains(*u.UpdateExpression, "#sa = if_not_exists(#sa, :at)") || u.ExpressionAttributeNames["#tr"] != "trigger" || len(u.ExpressionAttributeNames) != 6 ||
		!strings.Contains(*u.UpdateExpression, "#fb = if_not_exists(#fb, :at)") || !strings.HasSuffix(*u.UpdateExpression, "ADD #rn :one") {
		t.Fatalf("begin %s %v", *u.UpdateExpression, u.ExpressionAttributeNames)
	}
	if readS(u.ExpressionAttributeValues, ":at") != "2026-12-20T10:00:00.250Z" {
		t.Fatalf("stamp %v", u.ExpressionAttributeValues)
	}
	if err := s.Finish(ctx, "taxi", 3, "cube", "built", at); err != nil {
		t.Fatal(err)
	}
	if _, ok := db.update.ExpressionAttributeNames["#tr"]; ok || len(db.update.ExpressionAttributeNames) != 4 || !strings.Contains(*db.update.UpdateExpression, "#fe = if_not_exists(#fe, :at)") {
		t.Fatalf("finish names %v", db.update.ExpressionAttributeNames)
	}
	if err := s.Close(ctx, "taxi", 3, at); err != nil {
		t.Fatal(err)
	}
	if u := db.update; readS(u.Key, "sk") != "VERSION#000003#brief" || *u.UpdateExpression != "SET #ua = if_not_exists(#ua, :at)" || u.ExpressionAttributeNames["#ua"] != "understoodAt" {
		t.Fatalf("close %v %s %v", u.Key, *u.UpdateExpression, u.ExpressionAttributeNames)
	}
	db.err = errBoom
	if err := s.Begin(ctx, "taxi", 3, "cube", "sweep", at); !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "cube step of taxi") {
		t.Fatalf("err %v", err)
	}
}

func TestTimelineReadsTheMarksOfOneVersion(t *testing.T) {
	db := newMemoryTable()
	item := func(sk, step, started, ended string) map[string]types.AttributeValue {
		return map[string]types.AttributeValue{"pk": stringValue("TIMELINE#taxi"), "sk": stringValue(sk), "step": stringValue(step),
			"trigger": stringValue("event"), "startedAt": stringValue(started), "lastStartedAt": stringValue(started), "endedAt": stringValue(ended)}
	}
	first := item("VERSION#000001#cube", "cube", "2026-12-20T10:00:00.000Z", "2026-12-20T10:04:00.000Z")
	first["firstBegunAt"], first["firstEndedAt"], first["understoodAt"] = first["startedAt"], first["endedAt"], first["endedAt"]
	first["runs"] = &types.AttributeValueMemberN{Value: "2"}
	db.items["TIMELINE#taxi|VERSION#000001#cube"] = first
	db.items["TIMELINE#taxi|VERSION#000002#cube"] = item("VERSION#000002#cube", "cube", "2026-12-21T10:00:00.000Z", "")
	marks, err := NewTimeline(db, "t").ReadMarks(context.Background(), "taxi", 1)
	if err != nil || len(marks) != 1 {
		t.Fatalf("marks %+v %v", marks, err)
	}
	if m := marks[0]; m.Step != "cube" || m.Trigger != "event" || m.EndedAt.Sub(m.StartedAt) != 4*time.Minute || m.Runs != 2 || !m.FirstEnded.Equal(m.EndedAt) ||
		!m.FirstBegun.Equal(m.StartedAt) || !m.UnderstoodAt.Equal(m.EndedAt) {
		t.Fatalf("mark %+v", m)
	}
}
