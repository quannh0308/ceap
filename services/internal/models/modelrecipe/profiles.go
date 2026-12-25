package modelrecipe

import "fmt"

// ProfileProblems refuses a recipe whose blocks read entity profiles its job cannot reach: a group recipe on table
// columns reads the table's profiles, and the profiles of a table whose entities are people are kept in the personal
// store, which only the finders read. personal names the tables whose profiles live there.
func ProfileProblems(r Recipe, personal map[string]bool) []Problem {
	if !ReadsProfiles(r) || !personal[r.Table] {
		return nil
	}
	return []Problem{{Field: "table", Reason: fmt.Sprintf("the groups of %s are made from profiles of people, which CEAP keeps in the personal store; "+
		"a recipe job reads only the shared lake, so this recipe cannot run (the groups finder still shows the groups on the Learned page)", r.Table)}}
}

// ReadsProfiles says whether a recipe's blocks read its table's entity profiles: a group recipe whose inputs are all
// table columns.
func ReadsProfiles(r Recipe) bool {
	if r.Purpose != PurposeSegment {
		return false
	}
	for _, f := range r.Features() {
		if f.InputKind != "" && f.InputKind != InputTabular {
			return false
		}
	}
	return true
}
