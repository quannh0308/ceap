package prices

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var modelID = regexp.MustCompile(`(?:(?:us|eu|apac|global)\.)?(?:anthropic|amazon)\.(?:claude|nova|titan)[a-z0-9.:-]*`)

func TestEveryModelIDInTheCodeHasAPrice(t *testing.T) {
	ids := map[string]string{}
	for _, root := range []string{"../../../../infra/lib", "../../../internal", "../../../cmd"} {
		if err := filepath.WalkDir(root, collectIDs(ids)); err != nil {
			t.Fatal(err)
		}
	}
	if len(ids) < 5 {
		t.Fatalf("found only %d model ids: %v", len(ids), ids)
	}
	for id, path := range ids {
		if _, err := Price(id); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func collectIDs(ids map[string]string) fs.WalkDirFunc {
	return func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".go")) || strings.HasSuffix(path, "_test.go") {
			return err
		}
		body, err := os.ReadFile(path)
		for _, id := range modelID.FindAllString(string(body), -1) {
			ids[strings.TrimRight(id, ".:-")] = path
		}
		return err
	}
}

func TestAnUnknownModelIsAnError(t *testing.T) {
	for _, id := range []string{"", "anthropic.claude-opus-9", "meta.llama3", "amazon.nova-lite2"} {
		if _, err := Price(id); err == nil {
			t.Errorf("%q has a price", id)
		}
	}
}

func TestPricesReadTheBaseIDAndAddUp(t *testing.T) {
	p, err := Price("us.anthropic.claude-haiku-4-5-20251001-v1:0")
	if err != nil || p.InPer1K != 0.001 || p.OutPerMillion() != 5 {
		t.Fatalf("%+v %v", p, err)
	}
	if got := p.USD(4000, 600); math.Abs(got-0.007) > 1e-12 {
		t.Fatalf("usd %v", got)
	}
	if got := AthenaUSD(1); math.Abs(got-float64(AthenaMinScanBytes)/(1<<40)*5) > 1e-15 {
		t.Fatalf("athena minimum %v", got)
	}
	if got := GlueUSD(3600, true); got != GlueFlexDPUHour {
		t.Fatalf("flex %v", got)
	}
}
