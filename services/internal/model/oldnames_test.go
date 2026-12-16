package model

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestStoredMetricsWithTheOldKeyReadAsGainAtBudget(t *testing.T) {
	var fromMap, fromJSON, fromNew Metrics
	old := &types.AttributeValueMemberM{Value: map[string]types.AttributeValue{"k": &types.AttributeValueMemberN{Value: "20"}, "lift": &types.AttributeValueMemberN{Value: "0.15"}}}
	if err := fromMap.UnmarshalDynamoDBAttributeValue(old); err != nil || fromMap.GainAtBudget != 0.15 || fromMap.K != 20 {
		t.Fatalf("map %+v err %v", fromMap, err)
	}
	if err := fromJSON.UnmarshalDynamoDBAttributeValue(&types.AttributeValueMemberS{Value: `{"lift": 0.2}`}); err != nil || fromJSON.GainAtBudget != 0.2 {
		t.Fatalf("json %+v err %v", fromJSON, err)
	}
	if err := fromNew.UnmarshalDynamoDBAttributeValue(&types.AttributeValueMemberS{Value: `{"gainAtBudget": 0.3}`}); err != nil || fromNew.GainAtBudget != 0.3 {
		t.Fatalf("new %+v err %v", fromNew, err)
	}
}

func TestRenameOldKeysWritesTheNewNamesAndKeepsTheRest(t *testing.T) {
	old := `{"judge": {"measure": "liftAtTop", "minLiftAtTop": 0.1, "minLift": 0.02}, "intervals": {"liftAtTop": {"low": 0.1}}, "seed": 7}`
	var got map[string]any
	if err := json.Unmarshal(RenameOldKeys([]byte(old)), &got); err != nil {
		t.Fatal(err)
	}
	judge, intervals := got["judge"].(map[string]any), got["intervals"].(map[string]any)
	if judge["measure"] != "gainAtTop" || judge["minGainAtTop"] != 0.1 || judge["minGainAtBudget"] != 0.02 || intervals["gainAtTop"] == nil || got["seed"] != 7.0 {
		t.Fatalf("got %v", got)
	}
	if string(RenameOldKeys(nil)) != "" || string(RenameOldKeys([]byte("not json"))) != "not json" {
		t.Fatal("bad input must pass through")
	}
	var measure map[string]any
	_ = json.Unmarshal(RenameOldKeys([]byte(`{"measure": "lift", "items": [{"lift": 1}]}`)), &measure)
	if measure["measure"] != "gainAtBudget" || measure["items"].([]any)[0].(map[string]any)["gainAtBudget"] != 1.0 {
		t.Fatalf("got %v", measure)
	}
}

var oldNameReaders = map[string]int{
	"services/internal/model/oldnames.go":    6,
	"services/internal/model/registry.go":    2,
	"services/internal/brain/state.go":       1,
	"services/internal/brain/brain_test.go":  3,
	"services/internal/program/spec.go":      1,
	"services/internal/program/spec_test.go": 1,
}

func TestCodeHasOneNamePerLiftTerm(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	found := map[string]int{}
	for _, dir := range []string{"services", "jobs/src", "jobs/tests", "web/src", "infra/lib", "infra/test", "api", "apps"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "testdata" || d.Name() == "build" || d.Name() == "node_modules" || d.Name() == "__pycache__") {
				return filepath.SkipDir
			}
			if ext := filepath.Ext(path); d.IsDir() || ext == "" || !strings.Contains(".go .py .ts .tsx .yaml .yml .sql .json", ext) || strings.HasSuffix(path, "oldnames_test.go") {
				return nil
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if n := countBareLift(strings.ToLower(string(body))); n > 0 {
				rel, _ := filepath.Rel(root, path)
				found[filepath.ToSlash(rel)] = n
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !maps.Equal(found, oldNameReaders) {
		t.Fatalf("use uplift, gainAtBudget or gainAtTop; only the old-name readers may say lift: got %v, want %v", found, oldNameReaders)
	}
}

func countBareLift(text string) int {
	n := 0
	for i := strings.Index(text, "lift"); i >= 0; {
		if i < 2 || text[i-2:i] != "up" {
			n++
		}
		next := strings.Index(text[i+4:], "lift")
		if next < 0 {
			break
		}
		i += 4 + next
	}
	return n
}
