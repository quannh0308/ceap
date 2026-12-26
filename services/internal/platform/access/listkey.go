package access

import (
	"context"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// AllObjects is the list key of every reach that keeps every object: the system path, and a stage in mode off or log
// with no unit asked for, where a list drops nothing.
const AllObjects = "all"

// Spec is what a stored list needs to read again with the same reach: the roles behind it, the mode and the unit asked
// for. A list built from it keeps the objects the reach it came from keeps.
type Spec struct {
	Members []org.Member `json:"members,omitempty"`
	Mode    org.Mode     `json:"mode,omitempty"`
	Within  string       `json:"within,omitempty"`
}

// ListKey names the objects a reach keeps, so reaches that keep the same objects share one stored list: AllObjects
// when it keeps everything, else its mode, the unit asked for and its roles.
func (r Reach) ListKey(ctx context.Context) (string, Spec, error) {
	if r.System() || r.mode != org.ModeOn && r.within == "" {
		return AllObjects, Spec{}, nil
	}
	ms, err := r.memberships(ctx)
	if err != nil {
		return "", Spec{}, err
	}
	roles := make([]string, 0, len(ms))
	kept := make([]org.Member, 0, len(ms))
	for _, m := range ms {
		roles = append(roles, m.Unit+":"+string(m.Role))
		kept = append(kept, org.Member{Sub: m.Sub, Unit: m.Unit, Role: m.Role})
	}
	slices.Sort(roles)
	roles = slices.Compact(roles)
	return string(r.mode) + "|" + r.within + "|" + strings.Join(roles, ","), Spec{Members: kept, Mode: r.mode, Within: r.within}, nil
}

// ListReach is the reach a stored list's spec names; the AllObjects spec is the system reach.
func (d *Decider) ListReach(key string, s Spec) Reach {
	if key == AllObjects || d == nil {
		return SystemReach
	}
	return Reach{d: d, who: "list:" + key, members: s.Members, mode: s.Mode, within: s.Within, log: logOr(nil)}
}
