package cube

import (
	"regexp"
	"slices"
	"strings"
)

const (
	ActSetPrice = "set_price"
	ActMove     = "move"
	ActPlace    = "place"
	ActKeep     = "keep"
	ActOffer    = "offer"
	ActForecast = "forecast"
	ActBlock    = "block"
	ActReview   = "review"
	ActFix      = "fix"
	ActWatch    = "watch"
	ActAsk      = "ask"
	RolePicked  = "picked"
	RoleOffered = "offered"
)

var groundNumber = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)

// Role is one owner role the engine offers for a shape: the levers it holds and the goal it serves when the brief
// names none.
type Role struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Acts []string `json:"acts"`
	Goal string   `json:"goal"`
}

var shapeRoles = map[string][]Role{
	ShapeTrip: {
		{ID: "operator", Name: "Operator", Acts: []string{ActMove, ActWatch, ActAsk}, Goal: "more rides per hour"},
		{ID: "regulator", Name: "Regulator", Acts: []string{ActSetPrice, ActWatch}, Goal: "fees set for the right hours"},
		{ID: "fleet_owner", Name: "Fleet owner", Acts: []string{ActPlace, ActWatch}, Goal: "cars where the rides are"},
	},
	ShapeSnapshot: {
		{ID: "retention_lead", Name: "Retention lead", Acts: []string{ActKeep, ActOffer, ActAsk}, Goal: "keep customers"},
		{ID: "pricing_lead", Name: "Pricing lead", Acts: []string{ActSetPrice, ActOffer}, Goal: "revenue that stays"},
		{ID: "finance", Name: "Finance", Acts: []string{ActForecast}, Goal: "know the revenue at risk"},
	},
	ShapeTransaction: {
		{ID: "risk_lead", Name: "Risk lead", Acts: []string{ActBlock, ActReview}, Goal: "catch the risky transactions"},
		{ID: "finance", Name: "Finance", Acts: []string{ActForecast}, Goal: "know where the money moves"},
		{ID: "product", Name: "Product owner", Acts: []string{ActSetPrice, ActOffer, ActAsk}, Goal: "more transactions"},
	},
	ShapeLog: {
		{ID: "service_owner", Name: "Service owner", Acts: []string{ActFix, ActWatch}, Goal: "fewer warnings and errors"},
		{ID: "oncall", Name: "On-call engineer", Acts: []string{ActWatch, ActFix}, Goal: "find the noisy hours"},
		{ID: "capacity", Name: "Capacity planner", Acts: []string{ActForecast}, Goal: "know the load by hour"},
	},
	ShapeMeasure: {
		{ID: "planner", Name: "Operations planner", Acts: []string{ActForecast, ActWatch}, Goal: "plan for the weather ahead"},
		{ID: "data_steward", Name: "Data steward", Acts: []string{ActFix}, Goal: "readings that pass their checks"},
		{ID: "analyst", Name: "Climate analyst", Acts: []string{ActWatch}, Goal: "know how the readings move over the years"},
	},
}

// shopRoles are the roles of a shop's order lines: the shop owner, who asks buyers for reviews and to come back, leads,
// since an online shop's own lever is its buyers, not blocking payments.
var shopRoles = []Role{
	{ID: "shop_owner", Name: "Shop owner", Acts: []string{ActAsk, ActKeep, ActOffer}, Goal: "more reviews and buyers who come back"},
	shapeRoles[ShapeTransaction][1],
	shapeRoles[ShapeTransaction][2],
}

// bankRoles are the roles of bank transactions with no outcome to catch: finance leads, since with no fraud or risk
// label the bank's own lever is planning where the money moves.
var bankRoles = []Role{shapeRoles[ShapeTransaction][1], shapeRoles[ShapeTransaction][2], shapeRoles[ShapeTransaction][0]}

// RoleSet is which owner roles a family's plan offers: its shape's, a shop's, or a bank's with no outcome to catch.
type RoleSet string

const (
	RolesShape RoleSet = ""
	RolesShop  RoleSet = "shop"
	RolesBank  RoleSet = "bank"
)

// RolesOf is the role set of a plan: a shop's order lines lead with the shop owner, and transactions with no outcome
// column lead with finance.
func RolesOf(p Plan, shop bool) RoleSet {
	switch {
	case p.Shape != ShapeTransaction:
		return RolesShape
	case shop:
		return RolesShop
	case p.Outcome == "":
		return RolesBank
	}
	return RolesShape
}

// Roles are the three owner roles the engine offers for a shape, the default first; a shop's transactions lead with
// the shop owner, and transactions with no outcome lead with finance.
func Roles(shape string, set RoleSet) []Role {
	switch {
	case shape == ShapeTransaction && set == RolesShop:
		return slices.Clone(shopRoles)
	case shape == ShapeTransaction && set == RolesBank:
		return slices.Clone(bankRoles)
	}
	return slices.Clone(shapeRoles[shape])
}

// PickRole is the owner's role when it is one the shape offers, else the shape's first role, and whether the owner
// picked it.
func PickRole(shape, picked string, set RoleSet) (role Role, pick string) {
	roles := Roles(shape, set)
	if i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == picked }); i >= 0 {
		return roles[i], RolePicked
	}
	if len(roles) == 0 {
		return Role{}, RoleOffered
	}
	return roles[0], RoleOffered
}

// can is how well a role can act on a lever: 1 when it holds it, 0.3 when another role of the shape must, 0 when
// nobody can.
func (r Role) can(shape, lever string) (score float64, why string) {
	if lever == "" {
		return 0, "nobody can change this from the data"
	}
	if slices.Contains(r.Acts, lever) {
		return 1, r.Name + " can act on it"
	}
	for _, o := range shapeRoles[shape] {
		if slices.Contains(o.Acts, lever) {
			return 0.3, "the " + roleWho(o.Name) + " acts on this, not you, the " + roleWho(r.Name) + ", so it ranks lower"
		}
	}
	return 0, "nobody can change this from the data"
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
