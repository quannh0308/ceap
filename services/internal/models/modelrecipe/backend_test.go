package modelrecipe

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func ids(c Choice) string {
	out := make([]string, len(c.Candidates))
	for i, k := range c.Candidates {
		out[i] = k.ID
	}
	return strings.Join(out, ",")
}

func TestTheBackendRuleByPurposeAndKind(t *testing.T) {
	small, big := int64(100_000), int64(6_000_000)
	cases := []struct {
		name    string
		in      RuleInput
		rule    string
		want    string
		refused string
	}{
		{"tabular binary fits", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: small, Bytes: small * 80, Binary: true}, RuleGlue, "", ""},
		{"tabular binary too many rows", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: big, Bytes: big * 80, Binary: true}, RuleCandidates, "xgboost-sagemaker", ""},
		{"tabular binary too many bytes", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: small, Bytes: 3 << 30, Binary: true}, RuleCandidates, "xgboost-sagemaker", ""},
		{"tabular multi-class", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: small, Bytes: small * 80}, RuleCandidates, "xgboost-sagemaker", ""},
		{"tabular segment too big", RuleInput{Purpose: PurposeSegment, Kinds: []string{InputTabular}, Rows: big, Bytes: big * 80, Binary: true}, RuleCandidates, "kmeans-sagemaker", ""},
		{"text and tabular classify", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular, InputText}, Rows: small, Bytes: small * 80, Binary: true}, RuleCandidates, "xgboost-glue,embed_xgboost-sagemaker,finetune-sagemaker", ""},
		{"text and tabular multi-class", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular, InputText}, Rows: small, Bytes: small * 80}, RuleCandidates, "xgboost-sagemaker,embed_xgboost-sagemaker,finetune-sagemaker", ""},
		{"image only rank", RuleInput{Purpose: PurposeRank, Kinds: []string{InputImage}, Rows: small, Bytes: small * 8, Binary: true}, RuleCandidates, "embed_xgboost-sagemaker,finetune-sagemaker", ""},
		{"video event", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputVideo}, Rows: small, Binary: true}, RuleCandidates, "embed_xgboost-sagemaker,finetune-sagemaker", ""},
		{"image segment with tabular", RuleInput{Purpose: PurposeSegment, Kinds: []string{InputImage, InputTabular}, Rows: small, Binary: true}, RuleCandidates, "kmeans-glue,embed_kmeans-sagemaker", ""},
		{"text forecast", RuleInput{Purpose: PurposeForecast, Kinds: []string{InputTabular, InputText}, Rows: small, Binary: true}, RuleCandidates, "embed_xgboost-sagemaker", ""},
		{"image forecast", RuleInput{Purpose: PurposeForecast, Kinds: []string{InputImage}, Rows: small, Binary: true}, RuleRefused, "", "forecast"},
		{"glue pin too big", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: big, Binary: true, Backend: BackendGlue}, RuleRefused, "", "at most 5000000"},
		{"glue pin multi-class", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: small, Backend: BackendGlue}, RuleRefused, "", "two values"},
		{"finetune pin on text", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputText}, Rows: small, Binary: true, Learner: LearnerFinetune}, RuleCandidates, "finetune-sagemaker", ""},
		{"sagemaker pin on text keeps both media learners", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputText, InputTabular}, Rows: small, Binary: true, Backend: BackendSageMaker}, RuleCandidates, "embed_xgboost-sagemaker,finetune-sagemaker", ""},
		{"xgboost pin on tabular that fits", RuleInput{Purpose: PurposeClassify, Kinds: []string{InputTabular}, Rows: small, Binary: true, Learner: LearnerXGBoost}, RuleGlue, "", ""},
	}
	for _, c := range cases {
		got := PickBackend(c.in)
		if got.Rule != c.rule || ids(got) != c.want || !strings.Contains(got.Refused, c.refused) || got.Why == "" {
			t.Errorf("%s: want %s [%s] %q, got %s [%s] %q (%s)", c.name, c.rule, c.want, c.refused, got.Rule, ids(got), got.Refused, got.Why)
		}
	}
}

func TestTheBackendRuleIsPureAndOrdersSimplestFirst(t *testing.T) {
	purposes := []string{PurposeClassify, PurposeRank, PurposeSegment, PurposeForecast}
	order := map[string]int{LearnerXGBoost: 0, LearnerKMeans: 0, LearnerEmbedXGBoost: 1, LearnerEmbedKMeans: 1, LearnerFinetune: 2}
	rng := rand.New(rand.NewSource(51))
	for i := 0; i < 2000; i++ {
		in := RuleInput{Purpose: purposes[rng.Intn(len(purposes))], Kinds: randomKinds(rng), Rows: rng.Int63n(12_000_000), Bytes: rng.Int63n(5 << 30), Binary: rng.Intn(2) == 0}
		a, b := PickBackend(in), PickBackend(in)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("two calls differ for %+v", in)
		}
		if !simplestFirst(a, order) {
			t.Fatalf("candidates out of order for %+v: %s", in, ids(a))
		}
		if a.Rule == RuleGlue && (!a.GlueFit || !tabularOnly(in.Kinds) || !in.Binary) {
			t.Fatalf("glue picked for data it cannot train: %+v", in)
		}
	}
}

func randomKinds(rng *rand.Rand) []string {
	kinds := []string{}
	for _, k := range InputKinds {
		if rng.Intn(2) == 0 {
			kinds = append(kinds, k)
		}
	}
	return kinds
}

func simplestFirst(c Choice, order map[string]int) bool {
	for j := 1; j < len(c.Candidates); j++ {
		if order[c.Candidates[j-1].Learner] > order[c.Candidates[j].Learner] {
			return false
		}
	}
	return true
}

func TestARenamedRecipeGetsTheSameChoice(t *testing.T) {
	r := setBlock(Recipe{Purpose: PurposeClassify}, BlockFeatures, `{"inputs":[{"column":"complaint_text","inputKind":"text"},{"column":"amount","inputKind":"tabular"}]}`)
	renamed := setBlock(Recipe{Purpose: PurposeClassify}, BlockFeatures, `{"inputs":[{"column":"zz_1","inputKind":"text"},{"column":"q","inputKind":"tabular"}]}`)
	in := func(x Recipe) RuleInput {
		return RuleInput{Purpose: x.Purpose, Kinds: x.InputKindsOf(), Rows: 70_000, Bytes: 70_000 * 16, Binary: true}
	}
	a, b := PickBackend(in(r)), PickBackend(in(renamed))
	if !reflect.DeepEqual(a, b) || a.Rule != RuleCandidates {
		t.Fatalf("a renamed recipe changed the choice: %+v vs %+v", a, b)
	}
}
