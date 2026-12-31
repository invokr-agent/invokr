package read_file

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBatchBudgetIncludesFirstFileAndFraming(t *testing.T) {
	wsp, root := testPolicy(t, false)
	small := strings.Repeat("recoverable\n", 100)
	for name, text := range map[string]string{"large.txt": strings.Repeat("x", maxResultBytes), "small.txt": small} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := runReadFiles(context.Background(), []string{"large.txt", "small.txt"}, wsp, maxResultBytes)
	if len(got) > maxResultBytes || strings.Contains(got, "=== large.txt ===") {
		t.Fatalf("first file or header bypassed the cap: %d bytes", len(got))
	}
	if !strings.Contains(got, "=== small.txt ===\n"+small) || !strings.Contains(got, "another call): large.txt") {
		t.Fatalf("later file or omitted filename lost: %s", got)
	}
	page, err := runReadFile(context.Background(), "large.txt", readArgs{Offset: 1, Limit: 1}, wsp, maxResultBytes)
	if err != nil || page == "" {
		t.Fatalf("omitted file is not recoverable through single-file paging: %v", err)
	}
}

func TestBatchBudgetBoundsOmissionNotice(t *testing.T) {
	wsp, _ := testPolicy(t, false)
	paths := make([]string, 100)
	for i := range paths {
		paths[i] = strings.Repeat("long-missing-name", 100)
	}
	got := runReadFiles(context.Background(), paths, wsp, maxResultBytes)
	if len(got) > maxResultBytes || !strings.Contains(got, "requested paths exceeded the batch budget") || !strings.Contains(got, "original paths list") {
		t.Fatalf("unbounded notice or lost recovery guidance: %d bytes: %.300s", len(got), got)
	}
}

func TestBatchBudgetExactBoundary(t *testing.T) {
	wsp, root := testPolicy(t, false)
	const frames = "=== a.txt ===\n\n=== b.txt ===\n\n"
	a, b := strings.Repeat("a", 10000), strings.Repeat("b", maxResultBytes-10000-len(frames))
	for extra, whole := range map[string]bool{"": true, "+": false} {
		for name, text := range map[string]string{"a.txt": a, "b.txt": b + extra} {
			if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got := runReadFiles(context.Background(), []string{"a.txt", "b.txt"}, wsp, maxResultBytes)
		if len(got) > maxResultBytes || whole != (got == "=== a.txt ===\n"+a+"\n=== b.txt ===\n"+b+"\n") || whole == strings.Contains(got, "another call): b.txt") {
			t.Fatalf("extra %q: %d bytes, ends with %q", extra, len(got), got[len(got)-100:])
		}
	}
}

// Files that fit stay whole, those that don't share the rest, and the result
// stays under its budget whatever the mix is.
func TestBatchSharesWhatIsLeft(t *testing.T) {
	wsp, root := testPolicy(t, false)
	var paths []string
	for i, lines := range []int{5000, 200, 4000, 3000, 10} {
		paths = append(paths, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(filepath.Join(root, paths[i]), []byte(strings.Repeat("0123456789 abcdefg\n", lines)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, room := range []int{775, 3000, 7750, maxResultBytes} {
		got := runReadFiles(context.Background(), paths, wsp, room)
		if len(got) > room {
			t.Fatalf("room %d: %d bytes", room, len(got))
		}
		last := -1
		for _, path := range paths {
			at := strings.Index(got, "=== "+path+" ===\n")
			if at < 0 && !strings.Contains(got[strings.LastIndex(got, "=== not read"):], path) {
				t.Fatalf("room %d: %s is neither shown nor named", room, path)
			}
			if at >= 0 && at < last {
				t.Fatalf("room %d: order changed", room)
			}
			last = max(at, last)
		}
		if marked := strings.Count(got, `(truncated); call again with {"paths":["f`); room == maxResultBytes && marked != 3 {
			t.Fatalf("%d cut files carry a marker, want 3", marked)
		}
	}
}
