package writeup

import "testing"

func TestTheSameGroupRuleReadsGroupsNamedAsListItems(t *testing.T) {
	cases := []struct {
		name, a, b, want string
	}{
		{"a band named in a sentence and as a list item",
			"Customers who have been with us for 1-12 months have the highest rate of leaving at 36.73%. This goes with 90 out of 245 customers.",
			"Churned by tenure band: 36.7% at tenure 1-12 (245), 7.6% at tenure 13-24 (2,030), 5.7% at tenure 25-48 (2,725).", "1-12, 36.7%"},
		{"a named group in a list and a sentence",
			"Churn goes with contract most: 42.7% for contract Month-to-month (1,655 of 3,875); 11.3% for contract One year (166 of 1,473); 2.8% for contract Two year (48 of 1,695).",
			"Month-to-month customers leave at 42.68%, the highest of any contract.", "month-to-month, 42.7%"},
		{"a range written with to",
			"The amount band 10,000 to 100,000 holds 70.6% of the total amount.",
			"By amount band: 70.6% at 10,000 to 100,000, 20.1% at 1,000 to 10,000.", "10000-100000, 70.6%"},
		{"two lines on different groups", "Night rides are 30.2% of rides at 1-5 passengers.", "Weekend rides are 28.1% of rides at 6-9 passengers.", ""},
		{"one group, different values", "Tenure 1-12 churns at 36.7%.", "Tenure 1-12 holds 4.9% of customers.", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sameListGroup(&Fact{Text: c.a}, &Fact{Text: c.b}); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
