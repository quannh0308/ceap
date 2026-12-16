package ask

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestBuildRecordKeepsTheActionArm(t *testing.T) {
	for _, tt := range []struct{ arm, want string }{{"", "treated"}, {"challenger", "challenger"}} {
		rec := buildRecord(&store.Action{ActionID: "a", Arm: tt.arm})
		if rec.Arm == nil || *rec.Arm != tt.want {
			t.Fatalf("arm %q: got %v", tt.arm, rec.Arm)
		}
	}
}
