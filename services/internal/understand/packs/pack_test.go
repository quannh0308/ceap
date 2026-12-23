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
	"bank-1.1.0/pack.yaml":                  "ad46fb4fab35f9c2dc261bfe7a0b5df8db7c66ed8b6048aae475f2348becc40f",
	"bank-1.1.0/outcomes/fraud.yaml":        "0a4406e433b7ca03a8f197c45628142e86bc1592cec362c7591a087bf2307f98",
	"shop-1.1.0/pack.yaml":                  "3a0550526d277e2b390e350e1f4578826cf1eccdaab51e38f736140f8fd14770",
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

func TestResolveDefaultsToGeneralOnly(t *testing.T) {
	all := loadAll(t)
	got, err := Resolve(all, nil)
	if err != nil || len(got) != 1 || got[0].Name != "general" {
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
	want := map[string]string{"paysim": "bank@1.1.0", "online_retail": "shop@1.1.0", "olist": "shop@1.1.0"}
	for name, cols := range datasets {
		got, ok := Suggest(all, Named(cols...))
		if !ok || got.Pack != want[name] {
			t.Errorf("%s: %+v %v, want %s", name, got, ok, want[name])
		}
		t.Logf("%s: %s %+v", name, got.Reason, got.Scores)
	}
	if got, _ := Suggest(all, Named(datasets["paysim"]...)); !strings.HasSuffix(got.Reason, "columns match the bank pack") {
		t.Errorf("reason = %q", got.Reason)
	}
}

func TestSuggestNeedsAScoreAndAMargin(t *testing.T) {
	all := loadAll(t)
	if _, ok := Suggest(all, Named("a", "b", "c")); ok {
		t.Error("no match must not suggest")
	}
	if _, ok := Suggest(all, Named("price", "balance")); ok {
		t.Error("a tie must not suggest")
	}
	if _, ok := Suggest(all, nil); ok {
		t.Error("no columns must not suggest")
	}
}

var taxiColumns = Named("vendor_id", "tpep_pickup_datetime", "tpep_dropoff_datetime", "passenger_count", "trip_distance", "ratecode_id",
	"store_and_fwd_flag", "pu_location_id", "do_location_id", "payment_type", "fare_amount", "extra", "mta_tax", "tip_amount", "tolls_amount",
	"improvement_surcharge", "total_amount", "congestion_surcharge", "airport_fee")

var cardColumns = []Evidence{
	{Name: "row_id"}, {Name: "user"}, {Name: "card_index"}, {Name: "card"}, {Name: "timestamp"}, {Name: "amount"}, {Name: "use_chip"},
	{Name: "mcc"}, {Name: "merchant_id"}, {Name: "merchant_city"}, {Name: "merchant_state"}, {Name: "errors"},
	{Name: "is_fraud", TwoValued: true}, {Name: "scenario_id"}, {Name: "scenario"}, {Name: "origin"}, {Name: "split"},
	{Name: "episode"}, {Name: "is_probe", TwoValued: true},
	{Name: "episode"}, {Name: "card"}, {Name: "kind"}, {Name: "compromised_at"}, {Name: "stolen_at"},
}

func TestSuggestReadsTheCardFamilyAsBankFromItsFraudLabel(t *testing.T) {
	all := loadAll(t)
	got, ok := Suggest(all, cardColumns)
	if !ok || got.Pack != "bank@1.1.0" || !strings.Contains(got.Reason, "the fraud flag reads as its label") {
		t.Fatalf("card: %+v %v", got, ok)
	}
	for _, sc := range got.Scores {
		if sc.Pack == "shop@1.1.0" && len(sc.Labels) > 0 {
			t.Errorf("shop claims the fraud label: %+v", sc)
		}
	}
}

func TestATwoValueColumnNoPackNamesDoesNotDiluteTheScore(t *testing.T) {
	all := loadAll(t)
	cols := Named("account_id", "balance", "loan_id", "amount", "x1", "x2", "x3", "x4", "x5", "x6")
	cols = append(cols, Evidence{Name: "gender", TwoValued: true})
	got, ok := Suggest(all, cols)
	if !ok || got.Scores[0].Share < 4.0/11-1e-9 {
		t.Fatalf("got %+v %v", got, ok)
	}
}

func TestSuggestOffersTheTopTwoWhenNoPackWins(t *testing.T) {
	all := loadAll(t)
	got, ok := Suggest(all, taxiColumns)
	if ok {
		t.Fatalf("taxi columns must not pick a pack: %+v", got)
	}
	if len(got.Offers) != 0 || got.Closest == nil || !strings.Contains(got.Closest.Reason, "columns match the") {
		t.Fatalf("taxi: no pack passes the bar, so none is offered and the closest is named: %+v %+v", got.Offers, got.Closest)
	}
	tied := Named("account_id", "balance", "loan_id", "order_id", "product_id", "price", "x1", "x2", "x3", "x4")
	got, ok = Suggest(all, tied)
	for _, o := range got.Offers {
		for _, sc := range got.Scores {
			if sc.Pack == o.Pack && sc.Share < MinScore {
				t.Fatalf("an offer below the bar: %+v", sc)
			}
		}
	}
	if ok || len(got.Offers) > MaxOffers {
		t.Fatalf("tied columns: %+v %v", got, ok)
	}
}

func TestChooseNeverAddsShopByDefault(t *testing.T) {
	all := loadAll(t)
	if got := Choose(all, nil, taxiColumns); len(got) != 1 || got[0] != "general@1.0.0" {
		t.Errorf("taxi = %v", got)
	}
	if got := Choose(all, nil, cardColumns); len(got) != 2 || got[1] != "bank@1.1.0" {
		t.Errorf("card = %v", got)
	}
	if got := Choose(all, nil, Named(datasets["olist"]...)); len(got) != 2 || got[1] != "shop@1.1.0" {
		t.Errorf("olist = %v", got)
	}
	if got := Choose(all, []string{"general@1.0.0", "shop@1.0.0"}, cardColumns); got[1] != "shop@1.0.0" {
		t.Errorf("a confirmed choice wins: %v", got)
	}
}

func TestLatestKeepsTheNewestVersionAndOldVersionsStayLoadable(t *testing.T) {
	all := loadAll(t)
	if l := Latest(all); l["bank"].Version != "1.1.0" || l["shop"].Version != "1.1.0" {
		t.Errorf("latest = %v %v", l["bank"].Version, l["shop"].Version)
	}
	if _, err := Resolve(all, []string{"general@1.0.0", "shop@1.0.0", "bank@1.0.0"}); err != nil {
		t.Error(err)
	}
	if compareVersions("1.10.0", "1.9.0") <= 0 {
		t.Error("versions compare by number")
	}
}

func TestALabelColumnIsNamedByItsShapeNotItsRawName(t *testing.T) {
	cases := map[string]string{"is_returned": "the returned flag", "has_complaint": "the complaint flag", "churned": "the churned column", "Exited": "the exited column", "isFlaggedFraud": "the flagged fraud flag"}
	for in, want := range cases {
		if got := LabelWords(in); got != want {
			t.Fatalf("LabelWords(%q) = %q, want %q", in, got, want)
		}
	}
}
