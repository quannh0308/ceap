package modelrecipe

import (
	"strings"
	"testing"
)

func TestAGroupRecipeOnPeopleProfilesIsRefusedAndOneOnZonesIsNot(t *testing.T) {
	people := map[string]bool{"subscribers": true}
	got := ProfileProblems(Recipe{Purpose: PurposeSegment, Table: "subscribers"}, people)
	if len(got) != 1 || !strings.Contains(got[0].Reason, "personal store") {
		t.Fatalf("people profiles: %v", got)
	}
	if got := ProfileProblems(Recipe{Purpose: PurposeSegment, Table: "trips"}, people); len(got) != 0 {
		t.Fatalf("zone profiles: %v", got)
	}
	if got := ProfileProblems(Recipe{Purpose: PurposeClassify, Table: "subscribers"}, people); len(got) != 0 {
		t.Fatalf("a classify recipe reads no profiles: %v", got)
	}
}
