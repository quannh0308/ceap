package program

var (
	ActionKinds     = []string{"ask", "auto_fill", "enrich", "fix", "hold", "route", "hand_off", "guidance", "price_test"}
	AutoFillMethods = []string{"lookup_same_key"}
	AskChannels     = []string{"email", "sms", "push", "webhook"}
	BudgetKeys      = []string{
		"asks_per_owner_per_day", "asks_per_person_per_day", "api_spend_usd_per_day",
		"holds_per_day", "job_reruns_concurrent", "job_reruns_per_day",
	}
	SuccessMetrics = []string{"description_present_and_correct", "answered", "loss_vs_holdout", "time_to_fix", "outcome_query"}
	ChooseRules    = []string{DefaultChoose}
	HoldTimeouts   = []string{"keep_held", "release"}
	HoldErrors     = []string{"allow", "hold"}
	DefaultCosts   = map[string]float64{"auto_fill": 0.01, "ask": 0.1, "enrich": 0.02, "fix": 0.05}
	RouteModes     = []string{"webhook", "mcp"}
	HandOffTargets = []string{"s3", "webhook"}
	HandOffFormats = []string{"jsonl", "csv"}
	ApproveModes   = []string{"first_run", "every_run"}
	AskModes       = []string{AskModePlaceHour}
	PriceTestModes = []string{PriceTestRoute, PriceTestLetter}
)

const (
	MinHoldHours            = 1
	MaxHoldHours            = 168
	DefaultExpectedResponse = 0.2
	DefaultCost             = 0.1
	MinFixAttempts          = 1
	MaxFixAttempts          = 3
	StagePlaceholder        = "{{stage}}"
	MaxTopK                 = 20
	SpendBudgetKey          = "api_spend_usd_per_day"
	DefaultReceiptDays      = 3
	MaxReceiptDays          = 30
	ScheduleManual          = "manual"
	MetricOutcomeQuery      = "outcome_query"
	MaxOutcomeDays          = 365
	KindPriceTest           = "price_test"
	AskModePlaceHour        = "place_hour"
	PriceTestRoute          = "route"
	PriceTestLetter         = "letter"
)

func CostOf(a Action) float64 {
	if a.Cost != nil {
		return *a.Cost
	}
	if c, ok := DefaultCosts[a.Kind]; ok {
		return c
	}
	return DefaultCost
}

func ExpectedResponseOf(a Action) float64 {
	if a.ExpectedResponse != nil {
		return *a.ExpectedResponse
	}
	return DefaultExpectedResponse
}
