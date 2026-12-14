package main // ADAPT: the package name of the CLI's main package (the tests run in-process, in that package)

// Copy as adapter_test.go. This is the only contract-test file a tool edits.
// Everything the other templates need to know about the CLI is here. Each
// `// ADAPT:` comment marks a value or a function to change; the rest can stay.
// The templates prefix their own identifiers with ct/CT, so they don't collide
// with the CLI's names.

import (
	"bytes"
	"flag"
	"regexp"
	"testing"
)

// Where things live, relative to the directory the tests run in (the package
// directory).
const (
	ctCLIName       = "cfl"       // ADAPT: the binary name, as it appears in `cfl ...` examples
	ctSkillDir      = "skill/cfl" // ADAPT: the skill folder holding SKILL.md and references/
	ctReadmePath    = "README.md" // ADAPT: "" when there is no README to check
	ctVersionPath   = "VERSION"   // ADAPT
	ctChangelogPath = "CHANGELOG.md"
)

// Conventions, with the plugin's defaults.
const (
	ctUsageExit            = 2                 // ADAPT: the exit code of a usage error (a mistyped command line)
	ctCommandsHeader       = "Commands:"       // ADAPT: the root help line that starts the command list (ends at a blank line)
	ctEnvPrefix            = "Environment:"    // ADAPT: the help line naming every environment variable the tool reads
	ctUnknownFlagText      = "unknown flag"    // ADAPT: what the parser's error says for an unknown flag
	ctApplyFlag            = "--apply"         // ADAPT: the flag that turns a write's dry run into a write
	ctMoreLinePrefix       = "more: "          // the stderr status line of a capped list
	ctEmptyLine            = "no results"      // the stderr line of an empty result
	ctDryRunLine           = "dry run:"        // the stderr prefix of a dry run
	ctSkillUnprefixedSpans = false             // ADAPT: true when the skill names commands in spans without the tool name (`pr view ID` after `tool pr list`); the default needs `tool pr view`
	ctSkillBudget          = 6000              // ADAPT: bytes allowed for SKILL.md (references/ are not counted)
	ctGoldenDir            = "testdata/golden" // golden outputs live here; regenerate with: go test -run Golden -update-golden
)

// ctHelpFlagRe finds the flags a leaf's -h lists. Group 1 is the flag's long
// name, group 2 the value placeholder (empty for a bool flag).
// ADAPT: match your help layout. This one reads `  --limit N   text` lines.
var ctHelpFlagRe = regexp.MustCompile(`(?m)^  --([a-z][a-z0-9-]*)(?: ([A-Z][A-Z0-9_]*))?  `)

var (
	// ctGlobalFlags are flags that exist outside the leaves (root --version).
	// ADAPT
	ctGlobalFlags = []string{"help", "version"}
	// ctCommonFlags are registered on every leaf but may be left off the root
	// usage lines. ADAPT: none here.
	ctCommonFlags = []string{}
	// ctEnvNotConfig lists variables the code reads that are not configuration
	// and so need not be on the Environment line: caller attribution for a
	// usage log (the agent-detection variables the usage log reads). A kill-switch or any
	// other variable that changes behaviour (the usage log's off switch) IS
	// configuration and stays on the line. ADAPT: empty by default.
	ctEnvNotConfig = []string{}
	// ctOtherFlags are flags of other programs that the docs mention (a `git`
	// or `curl` example). ADAPT: keep empty unless a doc needs one.
	ctOtherFlags = []string{}
)

// ctHelpBudget is the byte budget of -h output for a node: the root (empty
// path), a group or a leaf. ADAPT: set the numbers per tool.
func ctHelpBudget(path []string) int {
	switch len(path) {
	case 0:
		return 1500
	case 1:
		return 800
	}
	return 900
}

// ctLeafList describes every runnable leaf command. ADAPT: one entry per
// leaf; keep it in step with the dispatcher (the drift test fails when a
// leaf is missing from here or from the root help).
func ctLeafList() []ctLeaf {
	return []ctLeaf{
		{
			Path:    []string{"version"},
			FlagSet: func() *flag.FlagSet { return ctFlagSetOf("version") },
			MaxArgs: 0,
			Kind:    "other",
			Golden:  true,
		},
	}
}

// ctFlagSetOf builds the leaf's FlagSet the way the CLI does.
func ctFlagSetOf(name string) *flag.FlagSet {
	var o options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	leaves[name].flags(fs, &o)
	return fs
}

// ctSampleValue is a value to give a non-bool flag when the tests only need
// the parser to accept it. ADAPT: return something valid for flags that
// validate their value.
func ctSampleValue(leaf ctLeaf, flagName string) string {
	if flagName == "limit" {
		return "1"
	}
	return "x"
}

// ctRunCLI runs the CLI in-process with args and reports what it printed, its
// exit code, and how much work it did. Each call starts from the same fake
// state, so one call never leaks into the next.
//
// ADAPT: set up the fake and call the CLI's entry point.
//   - API client: start an httptest server, point the base URL and a token at
//     it via t.Setenv, and count requests in Work (and non-GET requests in
//     Writes). A request the test did not expect is a failure of "no work".
//   - File reader: count the opens of the input in Work (a seam in the code
//     that opens it); Writes counts files written.
func ctRunCLI(t *testing.T, args ...string) ctResult {
	t.Helper()
	// ADAPT: the scaffold has no input to count, so Work and Writes stay 0
	// (nothing in it reads a file, the network or the keychain). The next
	// commit replaces this with a counting httptest server: set the base URL
	// and a token with t.Setenv, count requests in Work and non-GET requests
	// in Writes.
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return ctResult{Stdout: out.String(), Stderr: errb.String(), Code: code}
}

// ctEnvVars lists the environment variables the code reads.
// ADAPT: the directories to scan (the CLI package and any config or client
// packages), and extra reader function names beside Getenv and LookupEnv.
func ctEnvVars(t *testing.T) []string {
	return ctEnvVarsInSource(t, []string{"."})
}
