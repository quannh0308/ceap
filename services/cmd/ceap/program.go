package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/client"
)

func runProgram(ctx context.Context, args []string) int {
	if len(args) == 2 && args[0] == "validate" {
		return validateProgram(args[1], os.Stdout, os.Stderr)
	}
	if len(args) < 2 || args[0] != "create" {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	f, err := parseDatasetFlags(args[1:])
	if err != nil || len(f.args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	endpoint, tokens, err := openSession(ctx, f.stage)
	if err == nil {
		var api *client.API
		if api, err = client.NewAPI(http.DefaultClient, endpoint.APIURL, tokens.IDToken); err == nil {
			return createProgram(ctx, api, f.args[0], os.Stdout, os.Stderr)
		}
	}
	fmt.Fprintln(os.Stderr, err)
	return 1
}

func validateProgram(dir string, stdout, stderr io.Writer) int {
	specYAML, gapsSQL, err := program.LoadDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	b, problems := program.ParseBundle(specYAML, gapsSQL)
	var warnings []program.Warning
	if len(problems) == 0 {
		problems, warnings = program.ValidateRules(b)
	}
	for _, w := range warnings {
		fmt.Fprintf(stderr, "warning %s: %s\n", w.Path, w.Message)
	}
	for _, p := range problems {
		fmt.Fprintf(stdout, "%s: %s\n", p.Path, p.Message)
	}
	if len(problems) > 0 {
		return 1
	}
	fmt.Fprintf(stderr, "%s is valid\n", b.Spec.Program)
	return 0
}

func createProgram(ctx context.Context, api *client.API, dir string, stdout, stderr io.Writer) int {
	specYAML, gapsSQL, err := program.LoadDir(dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	created, isNew, err := api.CreateProgram(ctx, string(specYAML), string(gapsSQL))
	if problems := client.ReadProblems(err); len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(stdout, "%s: %s\n", p.Path, p.Message)
		}
		return 1
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, w := range created.Warnings {
		fmt.Fprintf(stderr, "warning %s: %s\n", w.Path, w.Message)
	}
	state := "unchanged"
	if isNew {
		state = "created"
	}
	fmt.Fprintf(stdout, "%s %s version %d\n", state, created.Id, created.Version)
	return 0
}
