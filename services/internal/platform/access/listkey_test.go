package access

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

func TestReachesThatKeepTheSameObjectsShareOneListKey(t *testing.T) {
	ctx := context.Background()
	if key, _, _ := SystemReach.ListKey(ctx); key != AllObjects {
		t.Fatalf("the system reach keeps everything: %q", key)
	}
	d := &Decider{}
	logged := Reach{d: d, who: "a", mode: org.ModeLog, members: []org.Member{{Unit: "u1", Role: org.Viewer}}}
	if key, _, _ := logged.ListKey(ctx); key != AllObjects {
		t.Fatalf("mode log with no unit keeps everything: %q", key)
	}
	a := Reach{d: d, who: "a", mode: org.ModeOn, members: []org.Member{{Sub: "a", Unit: "u2", Role: org.Admin}, {Sub: "a", Unit: "u1", Role: org.Viewer}}}
	b := Reach{d: d, who: "b", mode: org.ModeOn, members: []org.Member{{Sub: "b", Unit: "u1", Role: org.Viewer}, {Sub: "b", Unit: "u2", Role: org.Admin}}}
	ka, spec, _ := a.ListKey(ctx)
	kb, _, _ := b.ListKey(ctx)
	if ka != kb || ka != "on||u1:viewer,u2:admin" {
		t.Fatalf("the same roles share a key: %q %q", ka, kb)
	}
	if again := d.ListReach(ka, spec); again.mode != org.ModeOn || len(again.members) != 2 || again.within != "" {
		t.Fatalf("the spec reads again with the same reach: %+v", again)
	}
	if d.ListReach(AllObjects, Spec{}).System() != true {
		t.Fatal("the all key reads as the system")
	}
}
