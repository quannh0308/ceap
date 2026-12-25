package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type records map[string][]byte

func (r records) get(_ context.Context, key string) ([]byte, error) {
	if b, ok := r[key]; ok {
		return b, nil
	}
	return nil, errors.New("NoSuchKey")
}

func TestABundleRecordIsReadPerFamilyWithTheOldRecordAsAFallback(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	put := func(r records, key, family string) {
		raw, _ := json.Marshal(BlockBundle{App: "top-select", SHA256: sha, Family: family})
		r[key] = raw
	}
	r := records{}
	put(r, BundleRecordKey("top-select", sha), "shop_orders")
	put(r, BundleFamilyKey("top-select", sha, "shop_returns"), "shop_returns")
	for _, family := range []string{"shop_orders", "shop_returns"} {
		if b, err := ReadBundleRecord(context.Background(), r.get, "top-select", sha, family); err != nil || b.Family != family {
			t.Fatalf("%s: %+v %v", family, b, err)
		}
	}
	if _, err := ReadBundleRecord(context.Background(), r.get, "top-select", sha, "other_family"); err == nil || !strings.Contains(err.Error(), "uploaded to other_family") {
		t.Fatalf("the old record served another family: %v", err)
	}
	if BundleFamilyKey("top-select", sha, "shop_orders") == BundleFamilyKey("top-select", sha, "shop_returns") {
		t.Fatal("two families share one record key")
	}
}
