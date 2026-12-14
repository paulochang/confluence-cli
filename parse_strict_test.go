package main // ADAPT: same package as adapter_test.go

// Parse-strictness tests: the parser never turns a mistake into a silent
// wrong answer. Every case runs offline and must do no work: no request
// reaches the fake server, or the input file is never opened (ctResult.Work).
// Needs drift_test.go (shared types) and adapter_test.go.

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// ctWantUsageError fails unless r is a usage error that did no work.
func ctWantUsageError(t *testing.T, r ctResult, what string, args []string) {
	t.Helper()
	cmd := ctCLIName + " " + strings.Join(args, " ")
	if r.Code != ctUsageExit {
		t.Errorf("%s: %s: exit %d, want the usage code %d (stdout %q, stderr %q)", cmd, what, r.Code, ctUsageExit, r.Stdout, r.Stderr)
	}
	if r.Work != 0 || r.Writes != 0 {
		t.Errorf("%s: %s: did work (%d), want none: a usage error must come before any request or file access", cmd, what, r.Work)
	}
	if r.Stdout != "" {
		t.Errorf("%s: %s: wrote to stdout %q; a usage error goes to stderr", cmd, what, r.Stdout)
	}
	if !strings.Contains(r.Stderr, "error:") {
		t.Errorf("%s: %s: stderr %q has no `error:` line", cmd, what, r.Stderr)
	}
}

// TestUnknownCommandIsUsageError prevents a mistyped command or subcommand
// being ignored or run as something else.
func TestUnknownCommandIsUsageError(t *testing.T) {
	in := ctLoad(t)
	args := [][]string{{"no-such-command"}}
	for g := range in.groups {
		args = append(args, append(strings.Fields(g), "no-such-command"))
	}
	for _, a := range args {
		ctWantUsageError(t, ctRunCLI(t, a...), "unknown command", a)
	}
}

// TestUnknownFlagIsUsageError prevents a leaf skipping a flag it does not
// know (the answer would come from different arguments than the user typed).
// The flag goes before and after the positionals, since a parser that stops at
// the first positional fails only one of them.
func TestUnknownFlagIsUsageError(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		for _, order := range []string{"before", "after"} {
			a := l.valid("--no-such-flag") // after the positionals
			if order == "before" {
				a = l.args(append([]string{"--no-such-flag"}, append(append([]string{}, l.Args...), l.WriteArgs...)...)...)
			}
			r := ctRunCLI(t, a...)
			ctWantUsageError(t, r, "unknown flag "+order+" the arguments", a)
			if !strings.Contains(r.Stderr, "no-such-flag") {
				t.Errorf("%s %s: stderr %q does not name the flag", ctCLIName, strings.Join(a, " "), r.Stderr)
			}
		}
	}
}

// TestMissingValueIsUsageError prevents a non-bool flag at the end of the
// command line being read as empty or as zero. Bool flags are skipped.
func TestMissingValueIsUsageError(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		for _, f := range ctFlagsOf(t, l) {
			if f.Bool {
				continue
			}
			// The flag goes last, with no value after it.
			base := append(append([]string{}, l.Args...), l.WriteArgs...)
			a := l.args(append(base, "--"+f.Name)...)
			ctWantUsageError(t, ctRunCLI(t, a...), "--"+f.Name+" without a value", a)
		}
	}
}

// TestSurplusPositionalIsUsageError prevents an extra argument being
// ignored, and a missing one being defaulted. Variadic leaves (MaxArgs < 0)
// are exempt from the surplus check.
func TestSurplusPositionalIsUsageError(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if l.MaxArgs >= 0 {
			full := append([]string{}, l.Args...) // fill the leaf's positionals up to MaxArgs, then add one more
			for len(full) < l.MaxArgs {
				full = append(full, "filler-argument")
			}
			a := l.args(append(append(full, l.WriteArgs...), "surplus-argument")...)
			ctWantUsageError(t, ctRunCLI(t, a...), "one positional too many", a)
		}
		if l.MinArgs > 0 {
			a := l.args(append(append([]string{}, l.Args[:l.MinArgs-1]...), l.WriteArgs...)...)
			ctWantUsageError(t, ctRunCLI(t, a...), "one positional too few", a)
		}
	}
}

// TestHelpAnywhereRunsNothing prevents `-h` after positionals or flags being
// ignored (or the command running) instead of printing the leaf's help.
func TestHelpAnywhereRunsNothing(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		want := ctRunCLI(t, l.args("-h")...)
		for _, h := range []string{"-h", "--help"} {
			cases := [][]string{
				l.valid(h),
				l.args(append(append(append([]string{}, l.WriteArgs...), "--no-such-flag"), h)...),
				l.args(append(append([]string{}, l.Args...), h, "--no-such-flag")...),
			}
			for _, a := range cases {
				r := ctRunCLI(t, a...)
				if r.Code != 0 || r.Work != 0 || r.Writes != 0 {
					t.Errorf("%s %s: exit %d, work %d; want help, exit 0, no work", ctCLIName, strings.Join(a, " "), r.Code, r.Work)
				}
				if r.all() != want.all() || strings.TrimSpace(r.all()) == "" {
					t.Errorf("%s %s: output %q, want the leaf's help %q", ctCLIName, strings.Join(a, " "), r.all(), want.all())
				}
			}
		}
	}
}

// TestEveryHelpFlagIsAccepted is the reverse of the unknown-flag test:
// prevents `-h` listing a flag the parser rejects. Each flag listed in a
// leaf's help is passed (with a sample value for non-bool flags) and the
// parser must not call it unknown.
func TestEveryHelpFlagIsAccepted(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		for _, f := range ctHelpFlags(ctRunCLI(t, l.args("-h")...).all()) {
			extra := []string{"--" + f.Name}
			if !f.Bool {
				extra = append(extra, ctSampleValue(l, f.Name))
			}
			a := l.valid(extra...)
			r := ctRunCLI(t, a...)
			if strings.Contains(strings.ToLower(r.Stderr), ctUnknownFlagText) {
				t.Errorf("%s %s: `-h` lists --%s but the parser rejects it: %q", ctCLIName, strings.Join(a, " "), f.Name, r.Stderr)
			}
		}
	}
}

var ctJSONFieldsRe = regexp.MustCompile(`(?m)^JSON fields: (.+)$`)

// TestJSONFieldsAreListed (optional; set ctLeaf.JSON) prevents --json output
// carrying a key the help's `JSON fields:` line does not list. A listed field
// may be absent from a record: empty values are dropped.
func TestJSONFieldsAreListed(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if !l.JSON {
			continue
		}
		m := ctJSONFieldsRe.FindStringSubmatch(ctRunCLI(t, l.args("-h")...).all())
		if m == nil {
			t.Errorf("%s %s -h has no `JSON fields:` line", ctCLIName, l.name())
			continue
		}
		listed := map[string]bool{}
		for _, f := range strings.Split(m[1], ",") {
			listed[strings.TrimSpace(f)] = true
		}
		r := ctRunCLI(t, l.valid("--json")...)
		var records []map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(r.Stdout)), &records); err != nil {
			var one map[string]any
			if err2 := json.Unmarshal([]byte(strings.TrimSpace(r.Stdout)), &one); err2 != nil {
				t.Errorf("%s %s --json: stdout is not one JSON value: %v", ctCLIName, l.name(), err)
				continue
			}
			records = []map[string]any{one}
		}
		if len(records) == 0 {
			t.Errorf("%s %s --json: no records to check", ctCLIName, l.name())
		}
		if strings.Count(strings.TrimSpace(r.Stdout), "\n") > 0 {
			t.Errorf("%s %s --json: output is not one compact line", ctCLIName, l.name())
		}
		for _, rec := range records {
			for k := range rec {
				if !listed[k] {
					t.Errorf("%s %s --json: key %q is not on the help's `JSON fields:` line", ctCLIName, l.name(), k)
				}
			}
		}
	}
}
