package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestTripsAreFixedWidthRowsOfTenFields(t *testing.T) {
	file := newTrips(int64(len(header)) + 3*rowWidth)
	all, err := io.ReadAll(io.NewSectionReader(file, 0, file.size()))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(all), "\n"), "\n")
	if len(lines) != 4 || lines[0]+"\n" != header {
		t.Fatalf("lines %q", lines)
	}
	for _, line := range lines[1:] {
		if len(line) != rowWidth-1 || strings.Count(line, ",") != 9 {
			t.Fatalf("row %q has %d bytes and %d commas", line, len(line), strings.Count(line, ","))
		}
	}
	if !strings.HasPrefix(lines[2], "000000000001,2026-01-02,") {
		t.Fatalf("row 1 = %q", lines[2])
	}
}

func TestTripsReadTheSameBytesAtAnyOffset(t *testing.T) {
	file := newTrips(10_000)
	all, _ := io.ReadAll(io.NewSectionReader(file, 0, file.size()))
	for _, off := range []int64{0, 1, int64(len(header)) - 1, int64(len(header)) + 199, 5_000} {
		part := make([]byte, 333)
		n, err := file.ReadAt(part, off)
		if err != nil && !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if !bytes.Equal(part[:n], all[off:off+int64(n)]) {
			t.Fatalf("offset %d differs", off)
		}
	}
	if n, err := file.ReadAt(make([]byte, 10), file.size()); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("past the end: %d %v", n, err)
	}
	if file.size() < 10_000 || file.size()-10_000 >= rowWidth {
		t.Fatalf("size %d", file.size())
	}
}

func TestHandleNeedsTheWholeEvent(t *testing.T) {
	if _, err := handle(context.Background(), event{ID: "x"}); !errors.Is(err, errBadEvent) {
		t.Fatalf("err = %v", err)
	}
}
