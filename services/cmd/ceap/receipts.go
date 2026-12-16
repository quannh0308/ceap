package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type receiptAPI interface {
	PostResult(ctx context.Context, req gen.ResultSubmission) (gen.ResultCaptured, error)
}

type receiptLine struct {
	ReceiptToken string `json:"receiptToken"`
	Status       string `json:"status"`
}

func runReceipts(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("receipts", flag.ContinueOnError)
	stage := fs.String("stage", "", "stage name")
	if len(args) < 2 || args[0] != "send" || fs.Parse(args[2:]) != nil || config.ValidateStage(*stage) != nil {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	file, err := os.Open(args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer file.Close()
	api, err := openAPI(ctx, *stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return sendReceipts(ctx, api, file, os.Stdout, os.Stderr)
}

func sendReceipts(ctx context.Context, api receiptAPI, in io.Reader, stdout, stderr io.Writer) int {
	counts, rejected := map[string]int{}, 0
	scanner := bufio.NewScanner(in)
	for line := 1; scanner.Scan(); line++ {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		status, err := sendReceipt(ctx, api, scanner.Bytes())
		if err != nil {
			fmt.Fprintf(stderr, "line %d: %v\n", line, err)
			rejected++
			continue
		}
		counts[status]++
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, formatReceiptCounts(counts, rejected))
	if rejected > 0 {
		return 1
	}
	return 0
}

func sendReceipt(ctx context.Context, api receiptAPI, raw []byte) (string, error) {
	var r receiptLine
	if err := json.Unmarshal(raw, &r); err != nil {
		return "", fmt.Errorf("read receipt: %w", err)
	}
	if r.ReceiptToken == "" || r.Status == "" {
		return "", errors.New("a receipt needs receiptToken and status")
	}
	if _, err := api.PostResult(ctx, gen.ResultSubmission{Token: r.ReceiptToken, Kind: gen.Receipt, Answer: &r.Status}); err != nil {
		return "", fmt.Errorf("post receipt: %w", err)
	}
	return r.Status, nil
}

func formatReceiptCounts(counts map[string]int, rejected int) string {
	parts := make([]string, 0, len(counts)+1)
	for status, n := range counts {
		parts = append(parts, fmt.Sprintf("%s %d", status, n))
	}
	sort.Strings(parts)
	return fmt.Sprintf("receipts sent: %s; rejected %d", strings.Join(parts, ", "), rejected)
}
