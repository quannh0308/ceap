package modelrecipe

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func withInputs(r Recipe, inputs, train string) Recipe {
	r = setBlock(r, BlockFeatures, inputs)
	if train != "" {
		r = setBlock(r, BlockTrain, train)
	}
	return r
}

func TestAnXGBoostPinOnAnImageFeatureIsRefusedOnSaveWithTheReason(t *testing.T) {
	r := withInputs(loadRecipe(t, "retail-repeat-buyers"), `{"inputs":[{"column":"photo","inputKind":"image"},{"column":"country","inputKind":"tabular"}]}`,
		`{"learner":"xgboost"}`)
	got := problemsOf(r, retailFacts())
	if !strings.Contains(got, "blocks.train.settings: the xgboost learner reads tabular columns only, and this recipe reads image, tabular inputs") {
		t.Fatalf("want the xgboost pin refused with its reason, got %q", got)
	}
}

func TestPinsTheDataCanSupportAreKeptAndOthersRefused(t *testing.T) {
	base := loadRecipe(t, "retail-repeat-buyers")
	cases := []struct {
		inputs, train, want string
	}{
		{`{"inputs":[{"column":"note","inputKind":"text"}]}`, `{"learner":"finetune","backend":"sagemaker"}`, ""},
		{``, `{"learner":"xgboost","backend":"sagemaker"}`, ""},
		{``, `{"learner":"finetune"}`, "every input of this recipe is tabular"},
		{`{"inputs":[{"column":"clip","inputKind":"video"}]}`, `{"backend":"glue"}`, "the Glue backend trains tabular inputs only"},
		{`{"inputs":[{"column":"clip","inputKind":"sound"}]}`, ``, "inputKind: must be one of tabular, text, image, video"},
		{``, `{"learner":"deepnet"}`, "learner: must be one of"},
		{``, `{"learner":"kmeans"}`, "fits a segment recipe only"},
	}
	for _, c := range cases {
		r := base
		if c.inputs != "" {
			r = setBlock(r, BlockFeatures, c.inputs)
		}
		r = setBlock(r, BlockTrain, c.train)
		got := problemsOf(r, retailFacts())
		if (c.want == "" && got != "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Errorf("inputs %s train %s: want %q, got %q", c.inputs, c.train, c.want, got)
		}
	}
}

func TestTheBackendRuleKeepsGlueUnlessASageMakerPinAndReadsNoName(t *testing.T) {
	in := RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: 100_000, Bytes: 8_000_000, Binary: true}
	if c := PickBackend(in); c.Rule != RuleGlue || len(c.Candidates) != 0 || !c.GlueFit {
		t.Fatalf("a small tabular binary run keeps today's Glue flow: %+v", c)
	}
	in.Backend = BackendSageMaker
	c := PickBackend(in)
	if c.Rule != RuleCandidates || len(c.Candidates) != 1 || c.Candidates[0] != (Candidate{ID: "xgboost-sagemaker", Learner: LearnerXGBoost, Backend: BackendSageMaker}) {
		t.Fatalf("a SageMaker pin gives one xgboost candidate: %+v", c)
	}
	in.Kinds, in.Learner = []string{InputImage}, LearnerXGBoost
	if c := PickBackend(in); c.Rule != RuleRefused || !strings.Contains(c.Refused, "xgboost") {
		t.Fatalf("an xgboost pin on an image input is refused: %+v", c)
	}
	in = RuleInput{Purpose: PurposeForecast, Kinds: []string{InputVideo}}
	if c := PickBackend(in); c.Rule != RuleRefused || !strings.Contains(c.Refused, "forecast") {
		t.Fatalf("a forecast on video is refused: %+v", c)
	}
}

func TestAModelItemStoredBeforeMilestone51ReadsNotRecorded(t *testing.T) {
	old := Model{Version: 3, RecipeVersion: 2, Ref: "r", Path: "models/r/3/", Passed: true, TrainedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	item, err := attributevalue.MarshalMap(old)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"backend", "learner", "inputKind", "jobArn"} {
		if _, ok := item[k]; ok {
			t.Fatalf("an empty %s must not be written", k)
		}
	}
	var back Model
	if err := attributevalue.UnmarshalMap(item, &back); err != nil {
		t.Fatal(err)
	}
	words := back.Words()
	for _, k := range []string{"inputKind", "learner", "backend", "split", "dataVersion", "snapshotId", "manifestSha256", "codeVersion", "jobArn", "embedding", "servingModes", "packageArn"} {
		if words[k] != NotRecorded {
			t.Errorf("%s reads %q, want %q", k, words[k], NotRecorded)
		}
	}
	made := Made{Backend: BackendSageMaker, Learner: LearnerFinetune, DataVersion: 4, ServingModes: []string{"batch", "event"}}
	raw, _ := json.Marshal(Model{Version: 4, Made: made})
	var m Model
	_ = json.Unmarshal(raw, &m)
	if w := m.Words(); w["backend"] != "sagemaker" || w["dataVersion"] != "4" || w["servingModes"] != "batch, event" || w["split"] != NotRecorded {
		t.Fatalf("a recorded field reads as recorded: %v", w)
	}
}

type slotDB struct {
	DynamoAPI
	items map[string]map[string]types.AttributeValue
}

func (d *slotDB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	k := in.Item["pk"].(*types.AttributeValueMemberS).Value + "|" + in.Item["sk"].(*types.AttributeValueMemberS).Value
	if old, ok := d.items[k]; ok {
		var held SageMakerSlot
		_ = attributevalue.UnmarshalMap(old, &held)
		now := in.ExpressionAttributeValues[":t"].(*types.AttributeValueMemberS).Value
		me := in.ExpressionAttributeValues[":me"].(*types.AttributeValueMemberS).Value
		if held.Until.Format(time.RFC3339Nano) >= now && held.Holder != me {
			return nil, &types.ConditionalCheckFailedException{}
		}
	}
	d.items[k] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func TestASageMakerSlotHasOneHolderUntilItsLeaseEnds(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	s := &Store{db: &slotDB{items: map[string]map[string]types.AttributeValue{}}, table: "t", Now: func() time.Time { return now }}
	ctx := context.Background()
	lease := SageMakerSlot{Pool: "ml.g5.xlarge:spot", N: 1, Holder: "run-a", Until: now.Add(time.Hour)}
	if err := s.TakeSageMakerSlot(ctx, lease); err != nil {
		t.Fatal(err)
	}
	other := lease
	other.Holder = "run-b"
	if err := s.TakeSageMakerSlot(ctx, other); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("a second run waits on a held slot, got %v", err)
	}
	if err := s.TakeSageMakerSlot(ctx, lease); err != nil {
		t.Fatalf("the holder takes its own slot again: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err := s.TakeSageMakerSlot(ctx, other); err != nil {
		t.Fatalf("a lease that ran out frees the slot: %v", err)
	}
}

func TestAnAppRefIsAllowedOnlyOnCEAPsOwnTrainBlockAndOnNoOtherProtectedBlock(t *testing.T) {
	ref := &AppRef{App: "own-fit", SHA256: strings.Repeat("a", 64)}
	r := Recipe{Purpose: PurposeClassify}
	c := &checker{r: r}
	c.checkSource("blocks.train", BlockTrain, Block{Source: SourceDefault, Version: 1, App: ref})
	if len(c.problems) != 0 {
		t.Fatalf("CEAP's own train block may name an app candidate, got %+v", c.problems)
	}
	for _, name := range []string{BlockJudge, BlockAccept, BlockArm, BlockStore, BlockMonitor, BlockPromote} {
		c := &checker{r: r}
		c.checkSource("blocks."+name, name, Block{Source: SourceDefault, Version: 1, App: ref})
		if len(c.problems) != 1 || !strings.Contains(c.problems[0].Reason, "only a code block names an app") {
			t.Fatalf("the %s block takes no app, got %+v", name, c.problems)
		}
	}
	glue := Recipe{Purpose: PurposeClassify, Blocks: map[string]Block{BlockTrain: {Source: SourceDefault, Version: 1, Settings: json.RawMessage(`{"backend":"glue"}`)}}}
	c = &checker{r: glue}
	c.checkSource("blocks.train", BlockTrain, Block{Source: SourceDefault, Version: 1, App: ref})
	if len(c.problems) != 1 || !strings.Contains(c.problems[0].Reason, "may not pin the Glue backend") {
		t.Fatalf("a Glue pin and a train app cannot both hold, got %+v", c.problems)
	}
}
