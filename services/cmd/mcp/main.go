package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := runMain(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func runMain(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("ceap-mcp", flag.ContinueOnError)
	flags.SetOutput(errOut)
	stdio := flags.Bool("stdio", false, "speak MCP on standard input and output and forward to the stage")
	stage := flags.String("stage", "", "the stage to forward to in stdio mode")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	log := obs.Install(errOut)
	if !*stdio {
		start := runLambda
		if os.Getenv("CEAP_ROLE") == "agent" {
			start = runAgentLambda
		}
		if err := start(ctx, log); err != nil {
			log.Error("mcp lambda stopped", "error", err)
			return 1
		}
		return 0
	}
	if *stage == "" {
		fmt.Fprintln(errOut, "ceap-mcp --stdio needs --stage <stage>")
		return 2
	}
	if err := runStdio(ctx, *stage, in, out, log); err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}
