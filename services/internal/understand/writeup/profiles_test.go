package writeup

// profiles are the 44b column profiles of the Fin and Telco tables on dev, read on 2026-12-19: each key column and
// every column another table could reference it by.
var profiles = map[string][]Column{
	"fin_account":       {{"pk", 4475}, {"district_id", 77}, {"frequency", 3}, {"date", 1520}, {"fk_district_district_id", 77}},
	"fin_card":          {{"pk", 884}, {"disp_id", 893}, {"type", 3}, {"issued", 608}, {"fk_disp_disp_id", 897}},
	"fin_client":        {{"pk", 5343}, {"gender", 2}, {"district_id", 77}, {"fk_district_district_id", 77}, {"birth_date__h", 4732}},
	"fin_disp":          {{"pk", 5343}, {"client_id", 5381}, {"account_id", 4483}, {"type", 2}, {"fk_account_account_id", 4475}, {"fk_client_client_id", 5343}},
	"fin_district":      {{"pk", 77}, {"a2", 77}, {"a3", 8}},
	"fin_loan":          {{"pk", 679}, {"account_id", 677}, {"date", 553}, {"amount", 640}, {"fk_account_account_id", 681}},
	"fin_order":         {{"pk", 6471}, {"account_id", 3748}, {"bank_to", 13}, {"account_to", 6424}, {"amount", 4396}, {"fk_account_account_id", 3715}},
	"fin_trans":         {{"pk", 1051759}, {"account_id", 4483}, {"date", 2182}, {"type", 3}, {"amount", 35420}, {"account", 7624}, {"fk_account_account_id", 4475}},
	"telco_subscribers": {{"subscriber_id", 5042}, {"plan", 3}, {"signup_date", 894}, {"device_id", 5028}, {"home_cell", 40}, {"churned", 2}},
	"telco_plans":       {{"plan", 3}, {"plan_name", 3}, {"monthly_fee", 3}},
	"telco_complaints":  {{"complaint_id", 1266}, {"subscriber_id", 1094}, {"cell_id", 40}, {"complaint_time", 1085}, {"channel", 3}},
	"telco_sessions":    {{"session_id", 198397}, {"subscriber_id", 5042}, {"cell_id", 40}, {"start_time", 197959}, {"duration_s", 3588}},
	"telco_network":     {{"event_time", 59434}, {"host", 40}, {"level", 3}, {"template_id", 6}, {"j_cell", 40}},
	"telco_cells":       {{"cell_id", 40}, {"site", 10}, {"band", 3}},
}

// entityKeys are the confirmed entity keys of those tables on dev; fin_account's is wrong, which is why the rule
// reads the pk column first.
var entityKeys = map[string]string{"fin_account": "fk_district_district_id", "fin_trans": "pk", "fin_order": "fk_account_account_id",
	"fin_loan": "fk_account_account_id", "fin_district": "pk", "fin_disp": "fk_client_client_id", "fin_client": "pk", "fin_card": "fk_disp_disp_id",
	"telco_subscribers": "subscriber_id", "telco_plans": "plan", "telco_complaints": "complaint_id", "telco_sessions": "session_id",
	"telco_network": "j_cell", "telco_cells": "cell_id"}
