package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseEventsAndAllowList(t *testing.T) {
	input := strings.Join([]string{
		`{"Action":"skip","Package":"github.com/sofiworker/keel/empty"}`,
		`{"Action":"output","Package":"pkg/a","Test":"TestCap","Output":"=== RUN   TestCap\n"}`,
		`{"Action":"output","Package":"pkg/a","Test":"TestCap","Output":"    live_test.go:10: no CAP_NET_RAW: permission denied\n"}`,
		`{"Action":"output","Package":"pkg/a","Test":"TestCap","Output":"--- SKIP: TestCap (0.00s)\n"}`,
		`{"Action":"skip","Package":"pkg/a","Test":"TestCap"}`,
		`{"Action":"output","Package":"pkg/b","Test":"TestUring","Output":"    uring_test.go:18: io_uring unavailable: ENOSYS\n"}`,
		`{"Action":"skip","Package":"pkg/b","Test":"TestUring"}`,
		`{"Action":"output","Package":"pkg/c","Test":"TestBoom","Output":"    boom_test.go:5: boom\n"}`,
		`{"Action":"fail","Package":"pkg/c","Test":"TestBoom"}`,
		"",
	}, "\n")

	allows, err := compilePatterns([]string{"io_uring unavailable"})
	if err != nil {
		t.Fatalf("compilePatterns: %v", err)
	}

	rep, err := parseEvents(strings.NewReader(input), allows)
	if err != nil {
		t.Fatalf("parseEvents: %v", err)
	}
	if len(rep.skipped) != 2 {
		t.Fatalf("got %d skipped, want 2: %+v", len(rep.skipped), rep.skipped)
	}
	if rep.allowed != 1 || rep.unexpected != 1 {
		t.Fatalf("allowed=%d unexpected=%d, want 1 and 1", rep.allowed, rep.unexpected)
	}
	if !strings.Contains(rep.skipped[0].reason, "no CAP_NET_RAW") || rep.skipped[0].allowed {
		t.Fatalf("unexpected first skip: %+v", rep.skipped[0])
	}
	if !strings.Contains(rep.skipped[1].reason, "io_uring unavailable") || !rep.skipped[1].allowed {
		t.Fatalf("unexpected second skip: %+v", rep.skipped[1])
	}
	if len(rep.failed) != 1 || rep.failed[0].test != "TestBoom" {
		t.Fatalf("unexpected failed slice: %+v", rep.failed)
	}
}

func TestRunFailOnSkipAndSummary(t *testing.T) {
	input := strings.Join([]string{
		`{"Action":"output","Package":"pkg/a","Test":"TestSkip","Output":"    a_test.go:9: tcpdump | missing\n"}`,
		`{"Action":"skip","Package":"pkg/a","Test":"TestSkip"}`,
	}, "\n")

	summaryPath := filepath.Join(t.TempDir(), "summary.md")
	var out bytes.Buffer
	err := run([]string{"-fail-on-skip", "-summary", summaryPath}, strings.NewReader(input), &out)
	if err == nil {
		t.Fatal("expected error for unexpected skip with -fail-on-skip")
	}
	if !strings.Contains(out.String(), "[UNEXPECTED] pkg/a/TestSkip") {
		t.Fatalf("stdout missing unexpected skip: %q", out.String())
	}

	md, readErr := os.ReadFile(summaryPath)
	if readErr != nil {
		t.Fatalf("read summary: %v", readErr)
	}
	if !strings.Contains(string(md), `tcpdump \| missing`) {
		t.Fatalf("summary markdown not escaped: %q", string(md))
	}
}

func TestRunInvalidPattern(t *testing.T) {
	err := run([]string{"-allow", "["}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected error for invalid regexp")
	}
}

func TestParseEventsInvalidJSON(t *testing.T) {
	_, err := parseEvents(strings.NewReader("not-json\n"), nil)
	if err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestExtractSkipReasonFallback(t *testing.T) {
	if got := extractSkipReason([]string{"=== RUN   TestX\n", "--- SKIP: TestX (0.00s)\n"}); got != "(no reason recorded)" {
		t.Fatalf("got %q, want fallback", got)
	}
}

func TestFormatMarkdownNoSkips(t *testing.T) {
	var buf bytes.Buffer
	if err := formatMarkdown(&buf, report{}); err != nil {
		t.Fatalf("formatMarkdown: %v", err)
	}
	if !strings.Contains(buf.String(), "No tests were skipped.") {
		t.Fatalf("unexpected markdown: %q", buf.String())
	}
}

func TestParseEventsStripsUTF8BOM(t *testing.T) {
	input := "\ufeff{\"Action\":\"skip\",\"Package\":\"pkg/a\",\"Test\":\"TestBOM\"}\n"
	rep, err := parseEvents(strings.NewReader(input), nil)
	if err != nil {
		t.Fatalf("parseEvents with BOM: %v", err)
	}
	if len(rep.skipped) != 1 || rep.skipped[0].test != "TestBOM" {
		t.Fatalf("unexpected skipped slice: %+v", rep.skipped)
	}
}

func TestPatternListFlagValue(t *testing.T) {
	var p patternList
	if err := p.Set("foo"); err != nil {
		t.Fatalf("Set(foo): %v", err)
	}
	if err := p.Set("bar"); err != nil {
		t.Fatalf("Set(bar): %v", err)
	}
	if got := p.String(); got != "foo,bar" {
		t.Fatalf("String() = %q, want foo,bar", got)
	}
}
