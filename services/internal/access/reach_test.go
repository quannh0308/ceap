package access_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/access"
	"github.com/quannh0308/ceap/services/internal/org"
)

func reachOf(mode org.Mode, person string) (access.Reach, *bytes.Buffer) {
	m, d := exampleDecider(nil)
	m.Enforce = mode
	buf := &bytes.Buffer{}
	return d.InReach(person, mode, slog.New(slog.NewJSONHandler(buf, nil))), buf
}

var objects = []access.Object{{Kind: "dataset", ID: "paysim"}, {Kind: "dataset", ID: "olist_order_reviews"}, {Kind: "memo", ID: "fraud-memo"}}

func keptIDs(t *testing.T, r access.Reach) string {
	t.Helper()
	kept, err := access.Keep(context.Background(), r, "test", org.Read, objects, func(o *access.Object) access.Object { return *o })
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, o := range kept {
		ids = append(ids, o.ID)
	}
	return strings.Join(ids, ",")
}

func TestKeepDropsWhatIsOutsideReachInModeOn(t *testing.T) {
	cases := []struct {
		mode   org.Mode
		person string
		want   string
	}{
		{org.ModeOn, "tuan", ""},
		{org.ModeOn, "khoa", "olist_order_reviews"},
		{org.ModeOn, "linh", "paysim,olist_order_reviews,fraud-memo"},
		{org.ModeLog, "tuan", "paysim,olist_order_reviews,fraud-memo"},
		{org.ModeOff, "tuan", "paysim,olist_order_reviews,fraud-memo"},
	}
	for _, c := range cases {
		r, buf := reachOf(c.mode, c.person)
		if got := keptIDs(t, r); got != c.want {
			t.Errorf("%s %s: %s", c.mode, c.person, got)
		}
		if logged := strings.Contains(buf.String(), `"msg":"access_denied_shadow","operation":"test","person":"tuan","object":"dataset:paysim"`); logged != (c.mode == org.ModeLog) {
			t.Errorf("%s %s log: %s", c.mode, c.person, buf.String())
		}
	}
	if got := keptIDs(t, access.SystemReach); got != "paysim,olist_order_reviews,fraud-memo" {
		t.Errorf("system reach: %s", got)
	}
}

func TestWithinLimitsToAUnitInReach(t *testing.T) {
	ctx := context.Background()
	r, _ := reachOf(org.ModeOn, "linh")
	fraud, err := r.Within(ctx, "u_fraud")
	if err != nil || keptIDs(t, fraud) != "paysim,fraud-memo" {
		t.Fatalf("root admin within Fraud: %s %v", keptIDs(t, fraud), err)
	}
	khoa, _ := reachOf(org.ModeOn, "khoa")
	if _, err := khoa.Within(ctx, "u_fraud"); !errors.Is(err, org.ErrNotFound) {
		t.Errorf("Retail viewer within Fraud: %v", err)
	}
	if _, err := khoa.Within(ctx, "u_nothing"); !errors.Is(err, org.ErrNotFound) {
		t.Errorf("unknown unit: %v", err)
	}
	logged, _ := reachOf(org.ModeLog, "khoa")
	if w, err := logged.Within(ctx, "u_fraud"); err != nil || keptIDs(t, w) != "paysim,fraud-memo" {
		t.Errorf("mode log answers as off: %v", err)
	}
	var field *org.FieldError
	if _, err := access.SystemReach.Within(ctx, "u_fraud"); !errors.As(err, &field) {
		t.Errorf("no organization: %v", err)
	}
}

func TestTheRootObjectNeedsARoleOnTheRoot(t *testing.T) {
	for person, allow := range map[string]bool{"linh": true, "khoa": false, "tuan": false} {
		r, _ := reachOf(org.ModeOn, person)
		d, err := r.Decide(context.Background(), access.Root, org.Read)
		if err != nil || d.Allow != allow {
			t.Errorf("%s: %+v %v", person, d, err)
		}
	}
}

func TestPersonalFieldsHideOnlyThroughAGrantInModeOn(t *testing.T) {
	ctx, reviews := context.Background(), access.Object{Kind: "dataset", ID: "olist_order_reviews"}
	for _, c := range []struct {
		mode   org.Mode
		person string
		hide   bool
		shadow bool
	}{
		{org.ModeOn, "dao", true, false}, {org.ModeOn, "khoa", false, false}, {org.ModeLog, "dao", false, true}, {org.ModeOff, "dao", false, false},
	} {
		m, d := exampleDecider(nil)
		m.Enforce = c.mode
		m.Give("dao", "u_fraud", org.Scientist)
		m.Grants = []org.Grant{{Kind: "dataset", ID: "olist_order_reviews", Unit: "u_payments", Level: "read"}}
		buf := &bytes.Buffer{}
		hide, err := d.InReach(c.person, c.mode, slog.New(slog.NewJSONHandler(buf, nil))).HidesPersonal(ctx, reviews)
		if err != nil || hide != c.hide || strings.Contains(buf.String(), "personal_hidden_shadow") != c.shadow {
			t.Errorf("%s %s: %v %v %s", c.mode, c.person, hide, err, buf.String())
		}
	}
}

func TestObjectReachIsTheOwningUnitsReach(t *testing.T) {
	m, d := exampleDecider(nil)
	m.Enforce = org.ModeOn
	r, err := d.ObjectReach(context.Background(), access.Object{Kind: "dataset", ID: "olist_order_reviews"})
	if err != nil || keptIDs(t, r) != "olist_order_reviews" {
		t.Fatalf("Customer care's reach: %s %v", keptIDs(t, r), err)
	}
	r, err = d.ObjectReach(context.Background(), access.Object{Kind: "dataset", ID: "unowned"})
	if err != nil || keptIDs(t, r) != "paysim,olist_order_reviews,fraud-memo" {
		t.Fatalf("an unowned dataset works as the root: %s %v", keptIDs(t, r), err)
	}
}

var catalogKey = regexp.MustCompile(`CATALOG#(DATASET|PROGRAM)|(Dataset|Program)CatalogKey`)
var oneArgCatalogRead = regexp.MustCompile(`\.List(Datasets|Programs)\(\s*[A-Za-z_.()]+\s*\)`)

// allowedCatalogKeys may name the catalog keys: the store reads and writes them, and the move tool lists every object.
var allowedCatalogKeys = map[string]bool{"store/catalog.go": true, "store/datasets.go": true, "store/programs.go": true}

func TestEveryCatalogReadTakesAReach(t *testing.T) {
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "/gen/") {
			return err
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if catalogKey.Match(body) && !allowedCatalogKeys[filepath.ToSlash(rel)] {
			t.Errorf("%s reads the catalog without a reach", rel)
		}
		for _, m := range oneArgCatalogRead.FindAll(body, -1) {
			t.Errorf("%s: %s takes no reach", rel, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
