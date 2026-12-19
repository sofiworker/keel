package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
)

type testEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
	Output  string `json:"Output"`
}

type testKey struct {
	pkg  string
	test string
}

type skippedTest struct {
	pkg     string
	test    string
	reason  string
	allowed bool
}

type failedTest struct {
	pkg    string
	test   string
	output []string
}

type report struct {
	skipped    []skippedTest
	failed     []failedTest
	allowed    int
	unexpected int
}

type patternList []string

func (p *patternList) String() string {
	return strings.Join(*p, ",")
}

func (p *patternList) Set(value string) error {
	*p = append(*p, value)
	return nil
}

func compilePatterns(raw []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(raw))
	for _, s := range raw {
		re, err := regexp.Compile(s)
		if err != nil {
			return nil, fmt.Errorf("invalid -allow pattern %q: %w", s, err)
		}
		compiled = append(compiled, re)
	}
	return compiled, nil
}

func parseEvents(r io.Reader, allows []*regexp.Regexp) (report, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	outputs := make(map[testKey][]string)
	var rep report
	firstLine := true

	for scanner.Scan() {
		line := scanner.Text()
		if firstLine {
			line = strings.TrimPrefix(line, "\ufeff")
			firstLine = false
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return report{}, fmt.Errorf("decode go test json line %q: %w", line, err)
		}

		key := testKey{pkg: ev.Package, test: ev.Test}
		switch ev.Action {
		case "output":
			if ev.Output != "" {
				outputs[key] = append(outputs[key], ev.Output)
			}
		case "skip":
			if ev.Test == "" {
				continue
			}
			reason := extractSkipReason(outputs[key])
			entry := skippedTest{
				pkg:     ev.Package,
				test:    ev.Test,
				reason:  reason,
				allowed: isAllowed(ev.Package, ev.Test, reason, allows),
			}
			if entry.allowed {
				rep.allowed++
			} else {
				rep.unexpected++
			}
			rep.skipped = append(rep.skipped, entry)
		case "fail":
			if ev.Test != "" || len(outputs[key]) > 0 {
				rep.failed = append(rep.failed, failedTest{
					pkg:    ev.Package,
					test:   ev.Test,
					output: outputs[key],
				})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return report{}, fmt.Errorf("scan go test json: %w", err)
	}

	sort.Slice(rep.skipped, func(i, j int) bool {
		if rep.skipped[i].pkg != rep.skipped[j].pkg {
			return rep.skipped[i].pkg < rep.skipped[j].pkg
		}
		return rep.skipped[i].test < rep.skipped[j].test
	})
	sort.Slice(rep.failed, func(i, j int) bool {
		if rep.failed[i].pkg != rep.failed[j].pkg {
			return rep.failed[i].pkg < rep.failed[j].pkg
		}
		return rep.failed[i].test < rep.failed[j].test
	})
	return rep, nil
}

func extractSkipReason(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "--- SKIP:") || strings.HasPrefix(trimmed, "=== RUN") || strings.HasPrefix(trimmed, "=== PAUSE") || strings.HasPrefix(trimmed, "=== CONT") {
			continue
		}
		return trimmed
	}
	return "(no reason recorded)"
}

func isAllowed(pkg, test, reason string, allows []*regexp.Regexp) bool {
	target := fmt.Sprintf("%s/%s: %s", pkg, test, reason)
	for _, re := range allows {
		if re.MatchString(target) || re.MatchString(reason) {
			return true
		}
	}
	return false
}

func formatText(w io.Writer, rep report) error {
	for _, f := range rep.failed {
		label := f.pkg
		if f.test != "" {
			label = fmt.Sprintf("%s/%s", f.pkg, f.test)
		}
		if _, err := fmt.Fprintf(w, "FAIL %s\n", label); err != nil {
			return err
		}
		for _, line := range f.output {
			if _, err := io.WriteString(w, line); err != nil {
				return err
			}
		}
	}

	if _, err := fmt.Fprintf(w, "Skipped tests: %d total (%d allowed, %d unexpected)\n", len(rep.skipped), rep.allowed, rep.unexpected); err != nil {
		return err
	}
	for _, s := range rep.skipped {
		status := "UNEXPECTED"
		if s.allowed {
			status = "ALLOWED"
		}
		if _, err := fmt.Fprintf(w, "  [%s] %s/%s: %s\n", status, s.pkg, s.test, s.reason); err != nil {
			return err
		}
	}
	return nil
}

func formatMarkdown(w io.Writer, rep report) error {
	if _, err := fmt.Fprintf(w, "### Skipped tests (%d total, %d allowed, %d unexpected)\n\n", len(rep.skipped), rep.allowed, rep.unexpected); err != nil {
		return err
	}
	if len(rep.skipped) == 0 {
		_, err := fmt.Fprintln(w, "No tests were skipped.")
		return err
	}
	if _, err := fmt.Fprintln(w, "| Status | Package | Test | Reason |"); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w, "| --- | --- | --- | --- |"); err != nil {
		return err
	}
	for _, s := range rep.skipped {
		status := "UNEXPECTED"
		if s.allowed {
			status = "ALLOWED"
		}
		if _, err := fmt.Fprintf(w, "| %s | `%s` | `%s` | %s |\n", status, escapeMarkdown(s.pkg), escapeMarkdown(s.test), escapeMarkdown(s.reason)); err != nil {
			return err
		}
	}
	return nil
}

func escapeMarkdown(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}

func writeSummary(path string, rep report) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open summary %q: %w", path, err)
	}
	writeErr := formatMarkdown(f, rep)
	closeErr := f.Close()
	if writeErr != nil {
		return fmt.Errorf("write summary %q: %w", path, writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close summary %q: %w", path, closeErr)
	}
	return nil
}

func run(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("checkskips", flag.ContinueOnError)
	inputPath := fs.String("input", "", "path to go test -json output (default: stdin)")
	summaryPath := fs.String("summary", "", "optional path to append Markdown skip summary")
	failOnSkip := fs.Bool("fail-on-skip", false, "exit non-zero if any unexpected skip occurs")
	var allowPatterns patternList
	fs.Var(&allowPatterns, "allow", "regexp matching allowed skipped tests (repeatable)")

	if err := fs.Parse(args); err != nil {
		return err
	}
	allows, err := compilePatterns(allowPatterns)
	if err != nil {
		return err
	}

	reader := stdin
	if *inputPath != "" && *inputPath != "-" {
		f, err := os.Open(*inputPath)
		if err != nil {
			return fmt.Errorf("open input %q: %w", *inputPath, err)
		}
		defer func() { _ = f.Close() }()
		reader = f
	}

	rep, err := parseEvents(reader, allows)
	if err != nil {
		return err
	}
	if err := formatText(stdout, rep); err != nil {
		return err
	}
	if *summaryPath != "" {
		if err := writeSummary(*summaryPath, rep); err != nil {
			return err
		}
	}
	if *failOnSkip && rep.unexpected > 0 {
		return fmt.Errorf("found %d unexpected skipped test(s)", rep.unexpected)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "checkskips: %v\n", err)
		os.Exit(1)
	}
}
