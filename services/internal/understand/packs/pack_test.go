package packs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/quannh0308/ceap/packs"
)

var released = map[string]string{
	"bank/outcomes/cross-sell.yaml":         "6d0a1e87116d7376162425a5bbb020bde507e4f297e4b12220ce30a8bfb1819b",
	"bank/outcomes/dormant-account.yaml":    "63efea9e8af79910ebc4e4c712cf155728bc4e521e169f5c3c933b4245c85242",
	"bank/outcomes/fraud.yaml":              "0a4406e433b7ca03a8f197c45628142e86bc1592cec362c7591a087bf2307f98",
	"bank/outcomes/loan-default.yaml":       "2ad47e6e15c571d6b5c8472ed2fb178bfd8b581d4439db2f4d4373e9d37a8cf1",
	"bank/pack.yaml":                        "a233887c257d3b52f4f41948394c410e57565d655887fa323fe4baa3e67e6612",
	"general/pack.yaml":                     "f2c6112bc9856d43b38fa08d8417ac09eba72ae4510a42b203fdcc0fcec6c2a5",
	"telco/outcomes/churn.yaml":             "57976c6de9d1bf894e574133684e6afbc27d18a3f1ad00b984da9295f1f7f781",
	"telco/outcomes/network-complaint.yaml": "bcca2bc0e1a7c15d68c836a83152b4531586666124ab3b055221aacd34c951db",
	"telco/pack.yaml":                       "bcfa8a7f08af79e2036edf46933b63fa9f7bd8d1ad39b92e774a92e5af21bf1c",
	"shop/pack.yaml":                        "dbf1887e3bdfa131359d0e63d26c0cb80932b818ff5dc91c6dab6a810e0861bb",
}

func loadAll(t *testing.T) map[string]Pack {
	t.Helper()
	all, err := Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestLoadReadsTheThreePacks(t *testing.T) {
	all := loadAll(t)
	for _, id := range []string{"general@1.0.0", "shop@1.0.0", "bank@1.0.0"} {
		if _, ok := all[id]; !ok {
			t.Fatalf("missing %s in %v", id, all)
		}
	}
	bank := all["bank@1.0.0"]
	if len(bank.Outcomes) != 4 || bank.Outcomes[0].Learn.App != "fraud-check" {
		t.Fatalf("bank outcomes = %+v", bank.Outcomes)
	}
	for _, name := range []string{"account", "card", "loan"} {
		if r, _ := bank.Role(name); r.Kind != "entity" {
			t.Errorf("bank %s kind = %q, want entity", name, r.Kind)
		}
	}
	if bank.Words["type"]["CASH_OUT"] != "cash withdrawal" || !bank.Domain() || all["shop@1.0.0"].Domain() {
		t.Fatalf("bank words = %v", bank.Words)
	}
}

func TestReleasedPackBytesNeverChange(t *testing.T) {
	for name, want := range released {
		raw, err := fs.ReadFile(packs.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s changed (sha256 %s): a released pack needs a new version", name, got)
		}
	}
}

func TestValidateRejectsBadPacks(t *testing.T) {
	cases := map[string]string{
		"unknown kind":   "pack: x\nversion: 1.0.0\nroles:\n  - {name: a, kind: thing}\n",
		"duplicate role": "pack: x\nversion: 1.0.0\nroles:\n  - {name: a, kind: text}\n  - {name: a, kind: time}\n",
		"bad regex":      "pack: x\nversion: 1.0.0\nroles:\n  - {name: a, kind: text, names: ['(']}\n",
		"unknown need":   "pack: x\nversion: 1.0.0\nroles:\n  - {name: a, kind: flag}\ntables:\n  - {name: t}\noutcomes: [o.yaml]\n",
		"bad yaml":       "pack: [x\n",
	}
	for name, body := range cases {
		files := fstest.MapFS{"x/pack.yaml": {Data: []byte(body)}, "x/o.yaml": {Data: []byte("name: o\nneeds: [t.b]\n")}}
		if _, err := Load(files); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestResolveDefaultsToGeneralAndShop(t *testing.T) {
	all := loadAll(t)
	got, err := Resolve(all, nil)
	if err != nil || len(got) != 2 || got[1].Name != "shop" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := Resolve(all, []string{"bank@9.9.9"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown pack err = %v", err)
	}
}

var datasets = map[string][]string{
	"paysim":        {"step", "type", "amount", "nameOrig", "oldbalanceOrg", "newbalanceOrig", "nameDest", "oldbalanceDest", "newbalanceDest", "isFraud", "isFlaggedFraud"},
	"online_retail": {"Invoice", "StockCode", "Description", "Quantity", "InvoiceDate", "Price", "Customer ID", "Country"},
	"olist": {
		"order_id", "customer_id", "order_status", "order_purchase_timestamp", "order_approved_at", "order_delivered_carrier_date",
		"order_delivered_customer_date", "order_estimated_delivery_date", "customer_unique_id", "customer_zip_code_prefix", "customer_city",
		"customer_state", "order_item_id", "product_id", "seller_id", "shipping_limit_date", "price", "freight_value", "review_id",
		"review_score", "review_comment_title", "review_comment_message", "review_creation_date", "review_answer_timestamp",
		"product_category_name", "product_name_length", "product_description_length", "product_photos_qty", "product_weight_g",
	},
}

func TestSuggestPicksTheRightPackForEachDataset(t *testing.T) {
	all := loadAll(t)
	want := map[string]string{"paysim": "bank@1.0.0", "online_retail": "shop@1.0.0", "olist": "shop@1.0.0"}
	for name, cols := range datasets {
		got, ok := Suggest(all, cols)
		if !ok || got.Pack != want[name] {
			t.Errorf("%s: %+v %v, want %s", name, got, ok, want[name])
		}
		t.Logf("%s: %s %+v", name, got.Reason, got.Scores)
	}
	if got, _ := Suggest(all, datasets["paysim"]); !strings.HasSuffix(got.Reason, "columns match the bank pack") {
		t.Errorf("reason = %q", got.Reason)
	}
}

func TestSuggestNeedsAScoreAndAMargin(t *testing.T) {
	all := loadAll(t)
	if _, ok := Suggest(all, []string{"a", "b", "c"}); ok {
		t.Error("no match must not suggest")
	}
	if _, ok := Suggest(all, []string{"price", "balance"}); ok {
		t.Error("a tie must not suggest")
	}
	if _, ok := Suggest(all, nil); ok {
		t.Error("no columns must not suggest")
	}
}
