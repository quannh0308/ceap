package modelrecipe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"math"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

func TestSaltedArmsHoldOutTheShareAndDependOnTheSecret(t *testing.T) {
	a, b := make([]byte, SecretBytes), make([]byte, SecretBytes)
	b[0] = 1
	held, differ := 0, 0
	for i := range 20000 {
		k := fmt.Sprintf("customer-%d", i)
		if SaltedArm(a, k, 0.2) == ArmHoldout {
			held++
		}
		if SaltedArm(a, k, 0.2) != SaltedArm(b, k, 0.2) {
			differ++
		}
	}
	if share := float64(held) / 20000; math.Abs(share-0.2) > 0.015 {
		t.Fatalf("holdout share %.3f", share)
	}
	if differ < 4000 {
		t.Fatalf("only %d of 20000 arms change with the secret", differ)
	}
}

func TestArmRows(t *testing.T) {
	picks := []Pick{{UnitKey: "161#2016-06-03#18", Zone: "161", Day: "2016-06-03", Hour: 18, Score: 2140, Rank: 1}}
	nyc := Recipe{Arms: Arms{Kind: ArmsPairs, Holdout: 0.5}}
	rows, err := ArmRows(nyc, picks, []Pair{{Treated: "161", Held: "237"}}, nil)
	if err != nil || len(rows) != 2 || rows[1].UnitKey != "237#2016-06-03#18" || rows[1].Arm != ArmHoldout || rows[1].Rank != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := ArmRows(nyc, picks, nil, nil); !errors.Is(err, ErrNoTwin) {
		t.Fatalf("no twin: %v", err)
	}
	people := []Pick{{UnitKey: "c1", Rank: 1}, {UnitKey: "c2", Rank: 2}}
	prog := Recipe{RecipeID: "r", Arms: Arms{Kind: ArmsProgram, Holdout: 0.5, Program: "olist-review-reach"}}
	rows, _ = ArmRows(prog, people, nil, nil)
	for i, r := range rows {
		if r.Arm != string(chooser.AssignArm("olist-review-reach", people[i].UnitKey, 0.5)) {
			t.Fatalf("program arm of %s changed", r.UnitKey)
		}
	}
	salted := Recipe{Arms: Arms{Kind: ArmsSalted, Holdout: 0.2}}
	if _, err := ArmRows(salted, people, nil, nil); err == nil {
		t.Fatal("salted arms ran without the secret")
	}
	if rows, err := ArmRows(salted, people, nil, make([]byte, SecretBytes)); err != nil || len(rows) != 2 {
		t.Fatalf("%+v %v", rows, err)
	}
	if _, err := ArmRows(Recipe{Arms: Arms{Kind: "coin"}}, people, nil, nil); err == nil {
		t.Fatal("unknown arms ran")
	}
}

func TestArmSecretsAreDrawnOnceAndRead(t *testing.T) {
	sm := &recipetest.Secrets{Values: map[string]string{}}
	a := NewArmSecrets(sm, "dev")
	ctx := context.Background()
	if err := a.Ensure(ctx, "retail-repeat-buyers"); err != nil {
		t.Fatal(err)
	}
	first, err := a.Read(ctx, "retail-repeat-buyers")
	if err != nil || len(first) != SecretBytes {
		t.Fatalf("%v %v", first, err)
	}
	if err := a.Ensure(ctx, "retail-repeat-buyers"); err != nil {
		t.Fatal(err)
	}
	again, _ := a.Read(ctx, "retail-repeat-buyers")
	if !bytes.Equal(again, first) {
		t.Fatal("a second Ensure replaced the secret")
	}
	if ArmSecretName("dev", "x") != "ceap/dev/recipe-arms/x" {
		t.Fatal(ArmSecretName("dev", "x"))
	}
	if _, err := a.Read(ctx, "missing"); err == nil {
		t.Fatal("read a missing secret")
	}
	sm.Values["ceap/dev/recipe-arms/short"] = "AAAA"
	if _, err := a.Read(ctx, "short"); err == nil {
		t.Fatal("read a short secret")
	}
	a.random = func([]byte) (int, error) { return 0, errors.New("no entropy") }
	if err := a.Ensure(ctx, "other"); err == nil {
		t.Fatal("stored a secret with no entropy")
	}
}
