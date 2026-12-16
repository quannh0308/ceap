package home

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

var (
	ErrNotStartable = errors.New("this action cannot start from here")
	ErrBadProduct   = errors.New("bad product id")
	productID       = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,80}$`)
	cadenceRuns     = map[string]string{"daily": "daily 09:00", "weekly": "weekly(MON) 09:00"}
	askFields       = map[string]string{"review": "review", "photo": "photo", "question": "question"}
)

// Campaign is the program a campaign action creates.
type Campaign struct {
	SpecYAML, GapsSQL string
}

func BuildCampaign(f Family, a Action, cadence string, products []string) (Campaign, error) {
	s := f.Shop
	if a.Kind != KindCampaign || a.Ask == "" || s.Orders == "" || s.Lines == "" {
		return Campaign{}, fmt.Errorf("start %s on %s: %w", a.ID, f.ID, ErrNotStartable)
	}
	if cadence == "" {
		cadence = a.Cadence
	}
	run, ok := cadenceRuns[cadence]
	if !ok {
		return Campaign{}, fmt.Errorf("start %s with cadence %q: %w", a.ID, cadence, ErrNotStartable)
	}
	filter, err := filterProducts(s, products)
	if err != nil {
		return Campaign{}, err
	}
	gaps := campaignGaps(f, a.Ask, filter)
	if r, ok := business.FindReviewRoles(f.Group); ok && a.Ask == "review" {
		gaps = business.TargetGaps(r) + filter
	}
	return Campaign{SpecYAML: campaignSpec(f, a, run), GapsSQL: gaps}, nil
}

func filterProducts(s Shop, products []string) (string, error) {
	if len(products) == 0 {
		return "", nil
	}
	quoted := make([]string, 0, len(products))
	for _, p := range products {
		if !productID.MatchString(p) {
			return "", fmt.Errorf("%w: %q", ErrBadProduct, p)
		}
		quoted = append(quoted, "'"+p+"'")
	}
	return fmt.Sprintf("  AND CAST(l.%s AS varchar) IN (%s)\n", q(s.Item), strings.Join(quoted, ", ")), nil
}

func campaignJoins(s Shop) map[string]string {
	joins := map[string]string{"lines": s.Lines}
	if s.People != "" {
		joins["people"] = s.People
	}
	if s.Products != "" {
		joins["products"] = s.Products
	}
	return joins
}

func campaignSpec(f Family, a Action, run string) string {
	s := f.Shop
	joins := campaignJoins(s)
	if a.Ask == "review" && s.Reviews != "" {
		joins["reviews"] = s.Reviews
	}
	if a.Ask != "photo" {
		delete(joins, "products")
	}
	var lines []string
	for _, name := range []string{"lines", "people", "products", "reviews"} {
		if joins[name] != "" {
			lines = append(lines, fmt.Sprintf("  %s: %s\n", name, joins[name]))
		}
	}
	return fmt.Sprintf("program: %s\ndataset: %s\njoins:\n%sgaps: gaps.sql\nsubject: %s\nschedule: %s\n"+
		"eligibility:\n  cooldown_days: %d\nactions:\n  - kind: ask\n    who: customer\n    channel: email\n"+
		"choose: best_value_minus_cost\narbitration:\n  priority: 30\n  budget:\n    asks_per_person_per_day: 1\n"+
		"holdout: %.2f\nsuccess: answered\n", ProgramID(a.ID, f.ID), s.Orders, strings.Join(lines, ""), s.OrderKey, run, cmp.Or(a.CooldownDays, CooldownDay), max(a.Holdout, MinHoldout))
}

func campaignGaps(f Family, ask, filter string) string {
	s := f.Shop
	k, item := q(s.OrderKey), q(s.Item)
	owner, people := "o."+q(s.Buyer), ""
	if s.People != "" && s.Person != "" {
		owner = "u." + q(s.Person)
		people = fmt.Sprintf("JOIN {{dataset:people}} u ON u.%s = o.%s\n", q(s.PeopleKey), q(s.Buyer))
	}
	open, detail := "", "'bought items ' || array_join(array_agg(DISTINCT CAST(l."+item+" AS varchar)), ', ')"
	if ask == "photo" {
		open = fmt.Sprintf("JOIN {{dataset:products}} p ON p.%s = l.%s AND try_cast(p.%s AS integer) <= 1\n", item, item, q(s.Photos))
		detail = "'items with 1 photo or none: ' || array_join(array_agg(DISTINCT CAST(l." + item + " AS varchar)), ', ')"
	}
	return fmt.Sprintf("SELECT o.%s AS subject, '%s' AS field,\n  %s AS detail,\n  max(%s) AS person\n"+
		"FROM {{dataset}} o\nJOIN {{dataset:lines}} l ON l.%s = o.%s\n%s%s"+
		"WHERE o.%s = '%s'\n%sGROUP BY o.%s\n",
		k, askFields[ask], detail, owner, k, k, open, people, q(s.Status), strings.ReplaceAll(s.Done, "'", "''"), filter, k)
}
