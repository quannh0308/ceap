package program

var (
	ActionKinds     = []string{"ask", "auto_fill", "enrich", "fix", "hold", "route"}
	AutoFillMethods = []string{"lookup_same_key"}
	AskChannels     = []string{"email", "sms", "push", "webhook"}
	BudgetKeys      = []string{
		"asks_per_owner_per_day", "asks_per_person_per_day", "api_spend_usd_per_day",
		"holds_per_day", "job_reruns_concurrent", "job_reruns_per_day",
	}
	SuccessMetrics = []string{"description_present_and_correct", "answered", "loss_vs_holdout", "time_to_fix"}
	ChooseRules    = []string{DefaultChoose}
)
