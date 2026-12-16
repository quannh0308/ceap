package program

import (
	"strings"
	"testing"
)

func TestHashBundleSeparatesSpecAndSQL(t *testing.T) {
	a := HashBundle(Bundle{SpecYAML: "ab", GapsSQL: "c"})
	b := HashBundle(Bundle{SpecYAML: "a", GapsSQL: "bc"})
	if a == b || !strings.HasPrefix(a, "sha256:") || len(a) != len("sha256:")+64 {
		t.Fatalf("hashes %s and %s", a, b)
	}
	if a != HashBundle(Bundle{SpecYAML: "ab", GapsSQL: "c", Spec: Spec{Program: "ignored"}}) {
		t.Fatal("the hash depends on more than the stored text")
	}
}
