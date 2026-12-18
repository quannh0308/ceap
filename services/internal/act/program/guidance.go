package program

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// GuidancePlan is what a guidance program needs from CEAP's plan: the matched pairs, the place column, the hours and
// the message the owner's system shows.
type GuidancePlan struct {
	Dataset, Place, Hours, Message string
	Treated, Held                  []string
}

var zoneID = regexp.MustCompile(`^[0-9]{1,6}$`)

// GuidanceBundle is the program of a guidance plan: one guidance action whose executor is the route kind, gaps rows
// that name each pair zone's fixed arm, and a 50% holdout that the pairs carry.
func GuidanceBundle(p GuidancePlan) (Bundle, error) {
	if len(p.Treated) == 0 || len(p.Treated) != len(p.Held) {
		return Bundle{}, fmt.Errorf("a guidance program needs one held-out zone for each treated zone, got %d and %d", len(p.Treated), len(p.Held))
	}
	all := append(slices.Clone(p.Treated), p.Held...)
	for _, z := range all {
		if !zoneID.MatchString(z) {
			return Bundle{}, fmt.Errorf("zone %q is not a zone id", z)
		}
	}
	quote := func(zs []string) string { return "'" + strings.Join(zs, "', '") + "'" }
	gaps := fmt.Sprintf(`SELECT zone AS subject,
  CASE WHEN zone IN (%s) THEN 'pair_treated' ELSE 'pair_held' END AS field,
  'busy here now' AS reason,
  to_json(named_struct('zone', zone, 'hours', %s, 'message', %s)) AS detail
FROM (SELECT DISTINCT CAST(CAST(%s AS BIGINT) AS STRING) AS zone FROM {{dataset}}) z
WHERE zone IN (%s)
`, quote(p.Treated), sqlText(p.Hours), sqlText(p.Message), "`"+p.Place+"`", quote(all))
	spec := Spec{Program: "guidance-" + strings.ReplaceAll(p.Dataset, "_", "-"), Dataset: p.Dataset, Gaps: "gaps.sql", Subject: "pickup zone",
		Actions: []Action{{Kind: "guidance", Mode: "webhook", Arguments: map[string]string{"zones": strings.Join(p.Treated, ","), "hours": p.Hours, "message": p.Message}}},
		Choose:  DefaultChoose, Arbitration: Arbitration{Priority: DefaultPriority}, Holdout: MaxHoldout, Success: "outcome_query", Schedule: "daily 06:00",
		Outcome: &Outcome{SQL: fmt.Sprintf("SELECT CAST(CAST(%s AS BIGINT) AS STRING) AS subject, count(*) > 0 AS succeeded FROM {{dataset}} GROUP BY 1", "`"+p.Place+"`"), WindowDays: 28}}
	body, err := yaml.Marshal(spec)
	if err != nil {
		return Bundle{}, fmt.Errorf("encode the guidance program: %w", err)
	}
	return Bundle{Spec: spec, SpecYAML: string(body), GapsSQL: gaps}, nil
}

func sqlText(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
