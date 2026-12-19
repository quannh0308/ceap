package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"golang.org/x/term"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

const usage = "usage: ceap login|health --stage <stage>\n       ceap dataset upload <file> --id <id> --stage <stage> [--version <n> to resume]\n" +
	"       ceap dataset show <id> [--profile] --stage <stage>\n       ceap dataset confirm <id> --stage <stage>\n" +
	"       ceap program validate <dir>\n       ceap program create <dir> --stage <stage>\n" +
	"       ceap preview <program> [--day yyyy-mm-dd] --stage <stage>\n" +
	"       ceap run start <program> [--version n] [--day yyyy-mm-dd] --stage <stage>\n" +
	"       ceap run approve <runId> [--reject] --stage <stage>\n       ceap run status <runId> --stage <stage>\n" +
	"       ceap readout <program> [--from yyyy-mm-dd] [--to yyyy-mm-dd] [--json] --stage <stage>\n" +
	"       ceap receipts send <receipts.jsonl> --stage <stage>"

type terminal struct {
	in  *bufio.Reader
	out io.Writer
}

func (t terminal) ReadLine(label string) (string, error) {
	fmt.Fprintf(t.out, "%s: ", label)
	line, err := t.in.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	return strings.TrimSpace(line), nil
}

func (t terminal) ReadSecret(label string) (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return t.ReadLine(label)
	}
	fmt.Fprintf(t.out, "%s: ", label)
	secret, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(t.out)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", label, err)
	}
	return string(secret), nil
}

func main() {
	os.Exit(run(context.Background(), os.Args[1:]))
}

func run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "dataset":
		return runDataset(ctx, args[1:])
	case "program":
		return runProgram(ctx, args[1:])
	case "preview":
		return runPreview(ctx, args[1:])
	case "run":
		return runLive(ctx, args[1:])
	case "readout":
		return runReadout(ctx, args[1:])
	case "receipts":
		return runReceipts(ctx, args[1:])
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	stage := fs.String("stage", "", "stage name")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if err := config.ValidateStage(*stage); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	switch args[0] {
	case "login":
		return login(ctx, *stage)
	case "health":
		return health(ctx, *stage)
	default:
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
}

func tokenDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find config dir: %w", err)
	}
	return filepath.Join(base, "ceap"), nil
}

func login(ctx context.Context, stage string) int {
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(cfg), stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	prompter := terminal{in: bufio.NewReader(os.Stdin), out: os.Stderr}
	tokens, err := client.SignInAt(ctx, cip.NewFromConfig(cfg), http.DefaultClient, prompter, endpoint)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sign-in failed: %s\n", client.ErrorType(err))
		return 1
	}
	dir, err := tokenDir()
	if err == nil {
		err = client.SaveTokens(dir, stage, tokens)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "signed in to %s\n", stage)
	return 0
}

func openSession(ctx context.Context, stage string) (client.Endpoint, client.Tokens, error) {
	dir, err := tokenDir()
	if err != nil {
		return client.Endpoint{}, client.Tokens{}, err
	}
	tokens, err := client.LoadTokens(dir, stage)
	if err != nil {
		return client.Endpoint{}, client.Tokens{}, err
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return client.Endpoint{}, client.Tokens{}, fmt.Errorf("load aws config: %w", err)
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(cfg), stage)
	if err != nil {
		return client.Endpoint{}, client.Tokens{}, err
	}
	return endpoint, tokens, nil
}

func health(ctx context.Context, stage string) int {
	endpoint, tokens, err := openSession(ctx, stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	result, err := client.FetchHealth(ctx, http.DefaultClient, endpoint.APIURL, tokens.IDToken)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_ = json.NewEncoder(os.Stdout).Encode(result)
	return 0
}
