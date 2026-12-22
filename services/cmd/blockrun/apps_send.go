package main

import (
	"context"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

// sendAppHandler runs a send app on a list that names no person: the app reads only the treated rows of the written
// list and writes one message per row; CEAP's own send then delivers through the recipe's route, approve mode and
// rate limit. The app holds no route and no host.
func sendAppHandler(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if in.Recipe.IsPersonUnit() || in.Recipe.Unit.Kind == mr.UnitOrder {
		return runner.Handler{}, false, permanent("a list that names people takes no code send")
	}
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockSend, in.Version.App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	list, err := treatedList(ctx, in)
	if err != nil {
		return runner.Handler{}, false, err
	}
	if err := writeCopy(ctx, in, list, nil); err != nil {
		return runner.Handler{}, false, err
	}
	return appGlue(in, b, ba, len(list), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		return collectSend(ctx, in, b)
	}), true, nil
}

func treatedList(ctx context.Context, in *runner.BlockInput) ([]Unit, error) {
	data, err := mainData(in)
	if err != nil {
		return nil, err
	}
	list, err := readUnits(ctx, data, "targetList")
	if err != nil {
		return nil, err
	}
	return armRows(list, mr.ArmTreated), nil
}

// CheckSendRows is the send contract check: one row per treated unit with a message in words of at most 300
// characters; extra columns are dropped.
func CheckSendRows(rows []map[string]any, known map[string]string) (messages map[string]string, dropped int, err error) {
	if rows == nil {
		return nil, 0, permanent("the app returned no list of rows")
	}
	messages = map[string]string{}
	for i, row := range rows {
		key, ok := row["unitKey"].(string)
		unit, inList := known[key]
		if !ok || !inList {
			return nil, 0, permanent("row %d names no treated unit of the list", i+1)
		}
		msg, ok := row["message"].(string)
		if !ok || msg == "" || len([]rune(msg)) > maxMessage {
			return nil, 0, permanent("row %d: message must be words of at most %d characters", i+1, maxMessage)
		}
		if _, twice := messages[unit]; twice {
			return nil, 0, permanent("row %d writes a second message for one unit", i+1)
		}
		messages[unit] = msg
		dropped += len(row) - 2
	}
	return messages, dropped, nil
}

func collectSend(ctx context.Context, in *runner.BlockInput, b app.BlockBundle) (runner.Output, error) {
	out, keys, err := readAppOut(ctx, in, b.App)
	if err != nil {
		return runner.Output{}, err
	}
	messages, extra, err := CheckSendRows(out.Rows, keys.Keys)
	if err != nil {
		return runner.Output{}, err
	}
	sent, err := sendMessages(ctx, in, messages)
	if err != nil {
		return runner.Output{}, err
	}
	sent.Data["app"] = map[string]any{"app": b.App, "sha256": b.SHA256, "messages": len(messages), "droppedColumns": extra, "report": orMap(out.Report),
		"note": "What the app says about itself is shown and never used."}
	sent.Sentence = fmt.Sprintf("The app %s wrote %d messages. %s", b.App, len(messages), sent.Sentence)
	sent.CostUSD += appGlueUSD
	return sent, nil
}
