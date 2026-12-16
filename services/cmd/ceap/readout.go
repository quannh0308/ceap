package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

const statusInsufficient = "insufficient_data"

type readoutAPI interface {
	FetchReadout(ctx context.Context, id string, params gen.GetProgramReadoutParams) (gen.Readout, []byte, error)
}

type readoutFlags struct {
	stage, from, to string
	asJSON          bool
	args            []string
}

func parseReadoutFlags(args []string) (readoutFlags, error) {
	var f readoutFlags
	fs := flag.NewFlagSet("readout", flag.ContinueOnError)
	fs.StringVar(&f.stage, "stage", "", "stage name")
	fs.StringVar(&f.from, "from", "", "first run day yyyy-mm-dd")
	fs.StringVar(&f.to, "to", "", "last run day yyyy-mm-dd")
	fs.BoolVar(&f.asJSON, "json", false, "print the API response unchanged")
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return f, fmt.Errorf("parse flags: %w", err)
		}
		if args = fs.Args(); len(args) > 0 {
			f.args, args = append(f.args, args[0]), args[1:]
		}
	}
	return f, config.ValidateStage(f.stage)
}

func runReadout(ctx context.Context, args []string) int {
	f, err := parseReadoutFlags(args)
	if err != nil || len(f.args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	api, err := openAPI(ctx, f.stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return printReadout(ctx, api, f, os.Stdout, os.Stderr)
}

func buildReadoutParams(f readoutFlags) (gen.GetProgramReadoutParams, error) {
	var p gen.GetProgramReadoutParams
	for _, pair := range []struct {
		value string
		into  **openapi_types.Date
	}{{f.from, &p.From}, {f.to, &p.To}} {
		if pair.value == "" {
			continue
		}
		day, err := time.Parse(time.DateOnly, pair.value)
		if err != nil {
			return p, fmt.Errorf("day %q: %w", pair.value, err)
		}
		*pair.into = &openapi_types.Date{Time: day}
	}
	return p, nil
}

func printReadout(ctx context.Context, api readoutAPI, f readoutFlags, stdout, stderr io.Writer) int {
	params, err := buildReadoutParams(f)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	r, body, err := api.FetchReadout(ctx, f.args[0], params)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if f.asJSON {
		_, _ = stdout.Write(body)
	} else {
		writeReadout(stdout, &r)
	}
	if string(r.Status) == statusInsufficient {
		return 2
	}
	return 0
}

func writeReadout(w io.Writer, r *gen.Readout) {
	fmt.Fprintf(w, "program %s metric %s window %s..%s status %s\n", r.ProgramId, r.Metric, r.Window.From, r.Window.To, r.Status)
	for _, arm := range listArms(r) {
		fmt.Fprintf(w, "arm %s %d/%d rate %.3f\n", arm.name, arm.stats.Successes, arm.stats.Outcomes, arm.stats.Rate)
	}
	if l := r.Live; l != nil {
		fmt.Fprintf(w, "live check of %s: %s, %s\n", l.Challenger, l.Decision, l.Reason)
	}
	if r.Uplift != nil && len(r.Uplift.Ci95) == 2 {
		fmt.Fprintf(w, "uplift %.3f ci95 [%.3f, %.3f]\n", r.Uplift.Abs, r.Uplift.Ci95[0], r.Uplift.Ci95[1])
	}
	writeReadoutDetails(w, r)
}

type namedArm struct {
	name  string
	stats gen.ArmStats
}

func listArms(r *gen.Readout) []namedArm {
	if r.Arms.Challenger == nil {
		return []namedArm{{"treated", r.Arms.Treated}, {"holdout", r.Arms.Holdout}}
	}
	return []namedArm{{"champion", r.Arms.Treated}, {"challenger", *r.Arms.Challenger}, {"holdout", r.Arms.Holdout}}
}

func writeReadoutDetails(w io.Writer, r *gen.Readout) {
	for _, k := range r.Kinds {
		fmt.Fprintf(w, "kind %s executed %d success %.3f", k.Kind, k.Executed, k.SuccessRate)
		if k.AnswersPer1000 != nil {
			fmt.Fprintf(w, " answers/1000 %.0f", *k.AnswersPer1000)
		}
		fmt.Fprintln(w)
	}
	if a := r.Autofill; a != nil {
		fmt.Fprintf(w, "autofill masked accuracy %.3f checked %d expected correct %.3f\n", a.MaskedAccuracy, a.Checked, a.ExpectedCorrectRate)
	}
	for _, b := range r.Budget {
		fmt.Fprintf(w, "budget %s used %d deferred %d\n", b.Key, b.Used, b.Deferred)
	}
	fmt.Fprintf(w, "holdout share target %.3f actual %.3f\n", r.HoldoutShare.Target, r.HoldoutShare.Actual)
	if r.Replayed && r.ReplayAuc != nil && r.OrganicFactor != nil {
		fmt.Fprintf(w, "replayed auc %.3f organic factor %.2f\n", *r.ReplayAuc, *r.OrganicFactor)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(w, "warning %s\n", warning)
	}
}
