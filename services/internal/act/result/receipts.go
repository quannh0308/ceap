package result

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const ReceiptsFileSuffix = ".receipts.jsonl"

type ReceiptLine struct {
	ReceiptToken string `json:"receiptToken"`
	Status       string `json:"status"`
}

type ReceiptCounts struct {
	Statuses map[string]int `json:"statuses"`
	Rejected int            `json:"rejected"`
}

func ParseReceipt(raw []byte) (Input, error) {
	var r ReceiptLine
	if err := json.Unmarshal(raw, &r); err != nil {
		return Input{}, fmt.Errorf("read receipt: %w", ErrBadResult)
	}
	if r.ReceiptToken == "" || r.Status == "" {
		return Input{}, fmt.Errorf("a receipt needs receiptToken and status: %w", ErrBadResult)
	}
	return Input{Token: r.ReceiptToken, Kind: KindReceipt, Answer: r.Status}, nil
}

func CaptureReceipts(ctx context.Context, deps Deps, in io.Reader) (ReceiptCounts, error) {
	counts := ReceiptCounts{Statuses: map[string]int{}}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "" {
			continue
		}
		status, err := captureReceiptLine(ctx, deps, scanner.Bytes())
		if isRejected(err) {
			counts.Rejected++
			continue
		}
		if err != nil {
			return counts, err
		}
		counts.Statuses[status]++
	}
	if err := scanner.Err(); err != nil {
		return counts, fmt.Errorf("read the receipts file: %w", err)
	}
	return counts, nil
}

func captureReceiptLine(ctx context.Context, deps Deps, raw []byte) (string, error) {
	in, err := ParseReceipt(raw)
	if err != nil {
		return "", err
	}
	if _, err := CaptureResult(ctx, deps, in); err != nil {
		return "", err
	}
	return strings.TrimSpace(in.Answer), nil
}

func isRejected(err error) bool {
	return errors.Is(err, ErrBadResult) || errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrTokenExpired)
}
