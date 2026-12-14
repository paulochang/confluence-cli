package main // ADAPT: same package as adapter_test.go

// Output-budget tests: keep verbosity and format drift out of what the agent
// reads. Help and SKILL.md have byte budgets, each command's default output is
// pinned by a golden file, status lines have a fixed form on stderr, stdout
// carries no escape codes, and a write prints one line. Needs drift_test.go
// and adapter_test.go.

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var ctUpdateGolden = flag.Bool("update-golden", false, "rewrite the golden files in "+ctGoldenDir)

// TestHelpByteBudget prevents help growing: the agent reads it whenever it is
// unsure, so each node has a byte budget (set in the adapter).
func TestHelpByteBudget(t *testing.T) {
	in := ctLoad(t)
	check := func(path []string) {
		t.Helper()
		got := len(ctRunCLI(t, append(append([]string{}, path...), "-h")...).all())
		if want := ctHelpBudget(path); got > want {
			t.Errorf("`%s -h` is %d bytes, budget %d: trim it or move background to a help topic, and raise the budget only on purpose",
				strings.TrimSpace(ctCLIName+" "+strings.Join(path, " ")), got, want)
		}
	}
	check(nil)
	for g := range in.groups {
		check(strings.Fields(g))
	}
	for _, l := range in.leaves {
		check(l.Path)
	}
}

// TestSkillByteBudget prevents SKILL.md growing without bound; move detail to
// references/ instead. The references are not counted.
func TestSkillByteBudget(t *testing.T) {
	b := ctReadFile(t, ctSkillDir+"/SKILL.md")
	if len(b) > ctSkillBudget {
		t.Errorf("SKILL.md is %d bytes, budget %d: move detail into references/", len(b), ctSkillBudget)
	}
}

func ctGoldenName(l ctLeaf) string {
	return filepath.Join(ctGoldenDir, strings.Join(l.Path, "_")+".txt")
}

// TestGoldenDefaultOutput pins each leaf's default output (stdout, stderr and
// the exit code) against the fake, so any change to what the agent parses
// shows up as a diff in review. Regenerate with -update-golden.
func TestGoldenDefaultOutput(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if !l.Golden {
			continue
		}
		r := ctRunCLI(t, l.valid()...)
		got := fmt.Sprintf("$ %s %s\n# exit %d\n# stdout\n%s# stderr\n%s", ctCLIName, strings.Join(l.valid(), " "), r.Code, r.Stdout, r.Stderr)
		file := ctGoldenName(l)
		if *ctUpdateGolden {
			if err := os.MkdirAll(ctGoldenDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Errorf("%s: no golden file (run: go test -run Golden -update-golden): %v", l.name(), err)
			continue
		}
		if got != string(want) {
			t.Errorf("%s: default output changed (an interface change: update the skill and the changelog, then -update-golden)\n--- want\n%s--- got\n%s", l.name(), want, got)
		}
	}
}

// TestCappedListSaysMore prevents a capped list truncating silently: the
// `more:` line on stderr names the flag for the rest.
func TestCappedListSaysMore(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if l.Kind != "list" || l.CapArgs == nil {
			continue
		}
		r := ctRunCLI(t, l.valid(l.CapArgs...)...)
		if r.Code != 0 || !regexp.MustCompile(`(?m)^`+regexp.QuoteMeta(ctMoreLinePrefix)+`\S`).MatchString(r.Stderr) {
			t.Errorf("%s %s: exit %d, stderr %q; want exit 0 and a `%s<flag for the rest>` line", ctCLIName, strings.Join(l.valid(l.CapArgs...), " "), r.Code, r.Stderr, ctMoreLinePrefix)
		}
		if strings.Contains(r.Stdout, ctMoreLinePrefix) {
			t.Errorf("%s %s: the more: line is on stdout; it belongs on stderr", ctCLIName, l.name())
		}
	}
}

// TestEmptyResult prevents an empty list being silent or an error: stdout is
// empty, stderr says `no results` and the exit code is 0.
func TestEmptyResult(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if l.Kind != "list" || l.EmptyArgs == nil {
			continue
		}
		r := ctRunCLI(t, l.valid(l.EmptyArgs...)...)
		if r.Code != 0 || r.Stdout != "" || strings.TrimSpace(r.Stderr) != ctEmptyLine {
			t.Errorf("%s %s: exit %d, stdout %q, stderr %q; want exit 0, empty stdout, stderr %q", ctCLIName, strings.Join(l.valid(l.EmptyArgs...), " "), r.Code, r.Stdout, r.Stderr, ctEmptyLine)
		}
	}
}

var ctANSIRe = regexp.MustCompile("\x1b\\[|\x1b\\]")

// TestNoANSIInStdout prevents colour or terminal control codes in stdout: the
// agent runs in a shell without a terminal and pays for every byte.
func TestNoANSIInStdout(t *testing.T) {
	in := ctLoad(t)
	runs := [][]string{{"-h"}}
	for g := range in.groups {
		runs = append(runs, append(strings.Fields(g), "-h"))
	}
	for _, l := range in.leaves {
		runs = append(runs, l.args("-h"), l.valid())
		if l.JSON {
			runs = append(runs, l.valid("--json"))
		}
	}
	for _, a := range runs {
		if r := ctRunCLI(t, a...); ctANSIRe.MatchString(r.Stdout) {
			t.Errorf("%s %s: stdout has an ANSI escape: %q", ctCLIName, strings.Join(a, " "), r.Stdout)
		}
	}
}

func ctOneLine(s string) bool {
	return strings.HasSuffix(s, "\n") && strings.Count(s, "\n") == 1
}

// TestWriteDryRunThenApply prevents a write changing anything without the
// apply flag, and a write printing more than the identifier and new state:
// one line on stdout in both modes, and the dry run says so on stderr.
func TestWriteDryRunThenApply(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if l.Kind != "write" {
			continue
		}
		dry := ctRunCLI(t, l.valid()...)
		if dry.Code != 0 || dry.Writes != 0 || !ctOneLine(dry.Stdout) || !strings.Contains(dry.Stderr, ctDryRunLine) {
			t.Errorf("%s %s: exit %d, writes %d, stdout %q, stderr %q; want exit 0, no writes, one stdout line, a `%s` stderr line",
				ctCLIName, strings.Join(l.valid(), " "), dry.Code, dry.Writes, dry.Stdout, dry.Stderr, ctDryRunLine)
		}
		apply := ctRunCLI(t, l.valid(ctApplyFlag)...)
		if apply.Code != 0 || apply.Writes == 0 || !ctOneLine(apply.Stdout) || strings.TrimSpace(apply.Stderr) != "" {
			t.Errorf("%s %s: exit %d, writes %d, stdout %q, stderr %q; want exit 0, a write, exactly one stdout line, quiet stderr",
				ctCLIName, strings.Join(l.valid(ctApplyFlag), " "), apply.Code, apply.Writes, apply.Stdout, apply.Stderr)
		}
	}
}
