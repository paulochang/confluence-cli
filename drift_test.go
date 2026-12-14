package main // ADAPT: same package as adapter_test.go

// Drift tests: the root usage text, each command's -h, the dispatcher, the
// registered flags, the environment reads, SKILL.md (with references/) and the
// README must agree. The command inventory comes from the adapter's leaf
// list, never from the docs.
//
// This file also holds the types and helpers the other contract templates
// share, so copy it first. Everything runs offline against the adapter's
// fake; nothing here is specific to one tool.

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ctResult is the outcome of one in-process run.
type ctResult struct {
	Stdout, Stderr string
	Code           int
	Work           int // requests the fake server saw, or opens of the input file
	Writes         int // non-GET requests, or files written
}

// all is stdout and stderr together.
func (r ctResult) all() string { return r.Stdout + r.Stderr }

// ctLeaf describes one runnable command (see adapter_test.go).
type ctLeaf struct {
	Path      []string
	FlagSet   func() *flag.FlagSet // optional: the flags the parser registers
	MinArgs   int                  // fewest positionals
	MaxArgs   int                  // most positionals; -1 means variadic
	Args      []string             // positionals for a valid call (between MinArgs and MaxArgs)
	Kind      string               // "list", "read", "write" or "other"
	JSON      bool                 // has --json, with a `JSON fields:` help line
	Golden    bool                 // pin the default output (see output_budget_test.go)
	CapArgs   []string             // list: extra args that cap the output
	EmptyArgs []string             // list: extra args that match nothing
	WriteArgs []string             // write: extra args that make a valid call (the apply flag is added by the tests)
}

func (l ctLeaf) name() string { return strings.Join(l.Path, " ") }

// args is the leaf's path followed by extra.
func (l ctLeaf) args(extra ...string) []string {
	return append(append([]string{}, l.Path...), extra...)
}

// valid is a call that should succeed: the path, the valid positionals and the write args.
func (l ctLeaf) valid(extra ...string) []string {
	return l.args(append(append(append([]string{}, l.Args...), l.WriteArgs...), extra...)...)
}

type ctFlag struct {
	Name string
	Bool bool
}

// ctFlagsOf is the leaf's flags: from its FlagSet when the adapter gives one,
// else from what its -h lists.
func ctFlagsOf(t *testing.T, l ctLeaf) []ctFlag {
	t.Helper()
	if l.FlagSet == nil {
		return ctHelpFlags(ctRunCLI(t, l.args("-h")...).all())
	}
	var out []ctFlag
	l.FlagSet().VisitAll(func(f *flag.Flag) {
		b, ok := f.Value.(interface{ IsBoolFlag() bool })
		out = append(out, ctFlag{f.Name, ok && b.IsBoolFlag()})
	})
	return out
}

// ctHelpFlags parses the flag lines of a leaf's help text.
func ctHelpFlags(help string) []ctFlag {
	var out []ctFlag
	for _, m := range ctHelpFlagRe.FindAllStringSubmatch(help, -1) {
		out = append(out, ctFlag{m[1], len(m) < 3 || m[2] == ""}) // no group 2: every flag counts as bool
	}
	return out
}

func ctNames(fs []ctFlag) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	sort.Strings(out)
	return out
}

func ctHas(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func ctSorted(m map[string]bool) []string {
	var s []string
	for k := range m {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}

func ctReadFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ctSkillFiles is SKILL.md plus every references/*.md: the skill's text is
// spread over them (progressive disclosure), so the checks treat them as one.
func ctSkillFiles(t *testing.T) []string {
	t.Helper()
	refs, err := filepath.Glob(ctSkillDir + "/references/*.md")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(refs)
	return append([]string{ctSkillDir + "/SKILL.md"}, refs...)
}

func ctSkillText(t *testing.T) string {
	t.Helper()
	var parts []string
	for _, f := range ctSkillFiles(t) {
		parts = append(parts, ctReadFile(t, f))
	}
	return strings.Join(parts, "\n")
}

// ctInventory is everything the tests derive once from the adapter and the help.
type ctInventory struct {
	leaves     map[string]ctLeaf   // "note list" -> leaf
	groups     map[string][]string // "note" -> its children's names
	usagePath  map[string]bool     // command paths named by the root usage lines
	usageFlags map[string][]string // path -> every --flag on its usage line
	helpFlags  map[string][]string // path -> flags the leaf's -h lists
	allFlags   map[string]bool     // every flag any leaf lists, plus the global ones
}

var ctInv *ctInventory

var (
	ctFlagTokenRe = regexp.MustCompile(`--[a-z][a-z0-9-]*`)
	ctWordRe      = regexp.MustCompile(`^[a-z][a-z0-9|-]*$`)
	ctSpanRe      = regexp.MustCompile("`([^`\n]+)`")
)

func ctLoad(t *testing.T) *ctInventory {
	t.Helper()
	if ctInv != nil {
		return ctInv
	}
	in := &ctInventory{leaves: map[string]ctLeaf{}, groups: map[string][]string{}, usagePath: map[string]bool{},
		usageFlags: map[string][]string{}, helpFlags: map[string][]string{}, allFlags: map[string]bool{}}
	for _, l := range ctLeafList() {
		in.leaves[l.name()] = l
	}
	// A group is a path prefix that is not itself a leaf (a command that also
	// has subcommands is tested as a leaf).
	for _, l := range in.leaves {
		for i := 1; i < len(l.Path); i++ {
			g := strings.Join(l.Path[:i], " ")
			if _, isLeaf := in.leaves[g]; !isLeaf && !ctHas(in.groups[g], l.Path[i]) {
				in.groups[g] = append(in.groups[g], l.Path[i])
			}
		}
	}
	for _, g := range ctGlobalFlags {
		in.allFlags[g] = true
	}
	for _, l := range in.leaves {
		for _, f := range ctHelpFlags(ctRunCLI(t, l.args("-h")...).all()) {
			in.helpFlags[l.name()] = append(in.helpFlags[l.name()], f.Name)
			in.allFlags[f.Name] = true
		}
	}
	for _, line := range ctCommandLines(ctRunCLI(t, "-h").all()) {
		for _, words := range ctExpand(ctLeadingWords(line)) {
			path := strings.Join(words, " ")
			for n := len(words); n > 0; n-- {
				if _, ok := in.leaves[strings.Join(words[:n], " ")]; ok {
					path = strings.Join(words[:n], " ")
					break
				}
			}
			in.usagePath[path] = true
			in.usageFlags[path] = append(in.usageFlags[path], ctFlagTokenRe.FindAllString(line, -1)...)
		}
	}
	ctInv = in
	return in
}

// ctCommandLines is the indented lines of the root help's command block.
func ctCommandLines(root string) []string {
	i := strings.Index(root, ctCommandsHeader+"\n")
	if i < 0 {
		return nil
	}
	var out []string
	for _, l := range strings.Split(root[i+len(ctCommandsHeader)+1:], "\n") {
		if strings.TrimSpace(l) == "" || !strings.HasPrefix(l, " ") {
			break
		}
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

// ctExpand turns leading words with alternatives ("reopen|resolve") into
// one word list per combination.
func ctExpand(words []string) [][]string {
	out := [][]string{nil}
	for _, w := range words {
		var next [][]string
		for _, p := range out {
			for _, alt := range strings.Split(w, "|") {
				next = append(next, append(append([]string{}, p...), alt))
			}
		}
		out = next
	}
	return out
}

func ctLeadingWords(line string) []string {
	var ws []string
	for _, w := range strings.Fields(line) {
		if !ctWordRe.MatchString(w) {
			break
		}
		ws = append(ws, w)
	}
	return ws
}

// TestUsageMatchesDispatch prevents a command that exists in the adapter's
// leaf list (the dispatcher) but not in the root help, or the reverse.
func TestUsageMatchesDispatch(t *testing.T) {
	in := ctLoad(t)
	for p := range in.leaves {
		if !in.usagePath[p] {
			t.Errorf("root help has no line for %q, which the CLI dispatches", p)
		}
	}
	for _, p := range ctSorted(in.usagePath) {
		if _, ok := in.leaves[p]; !ok {
			t.Errorf("root help lists %q, which is not in the leaf list", p)
		}
	}
}

// TestHelpAtEveryLevel prevents -h, --help and help failing, printing nothing
// or doing work at the root, a group or a leaf.
func TestHelpAtEveryLevel(t *testing.T) {
	in := ctLoad(t)
	check := func(args ...string) ctResult {
		t.Helper()
		r := ctRunCLI(t, args...)
		if r.Code != 0 || strings.TrimSpace(r.all()) == "" || strings.Contains(r.all(), "error:") || r.Work != 0 {
			t.Errorf("%s %s: exit %d, work %d, output %q; want exit 0, no work, help text",
				ctCLIName, strings.Join(args, " "), r.Code, r.Work, r.all())
		}
		return r
	}
	for _, f := range []string{"-h", "--help", "help"} {
		check(f)
	}
	for g, children := range in.groups {
		for _, f := range []string{"-h", "--help", "help"} {
			r := check(append(strings.Fields(g), f)...)
			for _, c := range children {
				if !strings.Contains(r.all(), c) {
					t.Errorf("%s %s %s does not mention the subcommand %q", ctCLIName, g, f, c)
				}
			}
		}
	}
	for _, l := range in.leaves {
		for _, f := range []string{"-h", "--help"} {
			check(l.args(f)...)
		}
	}
}

// TestRequestedHelpOnStdout prevents requested help going to stderr: an agent
// pipes `-h` output to a search, and stderr would give it nothing.
func TestRequestedHelpOnStdout(t *testing.T) {
	in := ctLoad(t)
	var argsList [][]string
	argsList = append(argsList, []string{"-h"}, []string{"help"})
	for g := range in.groups {
		argsList = append(argsList, append(strings.Fields(g), "-h"))
	}
	for _, l := range in.leaves {
		argsList = append(argsList, l.args("-h"), l.args("--help"))
	}
	for _, a := range argsList {
		r := ctRunCLI(t, a...)
		if strings.TrimSpace(r.Stdout) == "" || r.Stderr != "" {
			t.Errorf("%s %s: help went to stderr or stdout is empty (stdout %d bytes, stderr %d bytes)",
				ctCLIName, strings.Join(a, " "), len(r.Stdout), len(r.Stderr))
		}
	}
}

// TestBareGroupIsUsageError prevents a group without a subcommand exiting 0
// or printing nothing: it lists the subcommands on stderr and exits with the
// usage code.
func TestBareGroupIsUsageError(t *testing.T) {
	for g, children := range ctLoad(t).groups {
		r := ctRunCLI(t, strings.Fields(g)...)
		if r.Code != ctUsageExit || r.Work != 0 || r.Stdout != "" {
			t.Errorf("%s %s: exit %d, work %d, stdout %q; want exit %d, no work, empty stdout", ctCLIName, g, r.Code, r.Work, r.Stdout, ctUsageExit)
		}
		for _, c := range children {
			if !strings.Contains(r.Stderr, c) {
				t.Errorf("%s %s: stderr does not list the subcommand %q", ctCLIName, g, c)
			}
		}
	}
}

// TestUsageFlagsMatchLeafHelp prevents root usage lines naming flags a command
// lacks, and flags the command lists that no usage line mentions.
func TestUsageFlagsMatchLeafHelp(t *testing.T) {
	in := ctLoad(t)
	for _, p := range ctSorted(in.usagePath) {
		if _, ok := in.leaves[p]; !ok {
			continue
		}
		for _, f := range in.usageFlags[p] {
			if !ctHas(in.helpFlags[p], f[2:]) && !ctHas(ctCommonFlags, f[2:]) {
				t.Errorf("root usage line for %q mentions %s, which `%s %s -h` does not list", p, f, ctCLIName, p)
			}
		}
		for _, f := range in.helpFlags[p] {
			if !ctHas(ctCommonFlags, f) && !ctHas(in.usageFlags[p], "--"+f) {
				t.Errorf("`%s %s -h` lists --%s, which no root usage line for it mentions", ctCLIName, p, f)
			}
		}
	}
}

// TestLeafHelpMatchesFlagSet prevents a leaf's -h listing a flag the parser
// lacks, or the parser registering a flag the help never shows. It runs for
// the leaves whose adapter entry has a FlagSet.
func TestLeafHelpMatchesFlagSet(t *testing.T) {
	for _, l := range ctLoad(t).leaves {
		if l.FlagSet == nil {
			continue
		}
		reg := ctNames(ctFlagsOf(t, l))
		listed := ctNames(ctHelpFlags(ctRunCLI(t, l.args("-h")...).all()))
		for _, f := range listed {
			if !ctHas(reg, f) {
				t.Errorf("`%s %s -h` lists --%s, which the FlagSet does not register", ctCLIName, l.name(), f)
			}
		}
		for _, f := range reg {
			if !ctHas(listed, f) {
				t.Errorf("`%s %s` registers --%s, which its -h does not list", ctCLIName, l.name(), f)
			}
		}
	}
}

// TestDocsFlagsAreRegistered prevents SKILL.md, a references file or the
// README recommending a flag no command has.
func TestDocsFlagsAreRegistered(t *testing.T) {
	in := ctLoad(t)
	docs := ctSkillFiles(t)
	if ctReadmePath != "" {
		docs = append(docs, ctReadmePath)
	}
	for _, doc := range docs {
		seen := map[string]bool{}
		for _, f := range ctFlagTokenRe.FindAllString(ctReadFile(t, doc), -1) {
			if !seen[f] && !in.allFlags[f[2:]] && !ctHas(ctOtherFlags, f) {
				t.Errorf("%s mentions %s, which no command registers", doc, f)
			}
			seen[f] = true
		}
	}
}

// ctSkillCoverage reads the code spans of text and returns the leaves they
// cover plus one message per span that names a command that does not exist.
// A span must start with the tool name, except when unprefixed is true: then a
// span whose leading words are exactly a command path also counts (a table
// row `pr view ID` / `pr diff ID`), and an unprefixed span never errors.
func ctSkillCoverage(in *ctInventory, text string, unprefixed bool) (map[string]bool, []string) {
	covered := map[string]bool{}
	var errs []string
	for _, m := range ctSpanRe.FindAllStringSubmatch(text, -1) {
		span := strings.ReplaceAll(strings.TrimSpace(m[1]), `\|`, "|") // a table cell escapes the pipe
		w := strings.Fields(span)
		prefixed := len(w) > 0 && w[0] == ctCLIName
		if prefixed {
			w = w[1:]
		} else if !unprefixed {
			continue
		}
		if len(w) == 0 || strings.ContainsAny(w[0], "<-[.") || w[0] == "help" {
			continue
		}
		for _, words := range ctExpand(ctLeadingWords(strings.Join(w, " "))) {
			leaf := ""
			if prefixed {
				for n := len(words); n > 0 && leaf == ""; n-- {
					if _, ok := in.leaves[strings.Join(words[:n], " ")]; ok {
						leaf = strings.Join(words[:n], " ")
					}
				}
			} else if _, ok := in.leaves[strings.Join(words, " ")]; ok {
				leaf = strings.Join(words, " ")
			}
			if leaf != "" {
				covered[leaf] = true
			} else if prefixed && !ctIsGroupPrefix(in, words) {
				errs = append(errs, "skill code span `"+span+"` names \""+strings.Join(words, " ")+"\", which is not a command")
			}
		}
	}
	return covered, errs
}

// TestSkillCoversCommands prevents the skill missing a command, or showing
// `tool ...` examples with a command that does not exist. Any skill file may
// carry the example. A span may name alternatives (`tool pr reopen|resolve ID`).
// With ctSkillUnprefixedSpans, spans without the tool name also count.
func TestSkillCoversCommands(t *testing.T) {
	in := ctLoad(t)
	covered, errs := ctSkillCoverage(in, ctSkillText(t), ctSkillUnprefixedSpans)
	for _, e := range errs {
		t.Error(e)
	}
	for p := range in.leaves {
		if !covered[p] {
			t.Errorf("the skill (SKILL.md and references/) has no `%s %s ...` code span for the command %q", ctCLIName, p, p)
		}
	}
}

// TestSkillSpanModes pins the two matching modes on a fixed text: strict
// (default) counts only spans starting with the tool name; the unprefixed mode
// also counts a bare command path, and neither mode accepts an unknown command
// after the tool name.
func TestSkillSpanModes(t *testing.T) {
	in := ctLoad(t)
	var first, second ctLeaf
	for _, l := range in.leaves {
		if len(l.Path) > 0 {
			first, second = second, l
		}
	}
	if first.Path == nil {
		t.Skip("needs two leaves")
	}
	text := "`" + ctCLIName + " " + first.name() + "` and `" + second.name() + " ARG` and `" + ctCLIName + " nosuchcommand`"
	strict, errs := ctSkillCoverage(in, text, false)
	if !strict[first.name()] || strict[second.name()] || len(errs) != 1 {
		t.Errorf("strict mode: covered %v, errors %v; want only %q covered and one error", strict, errs, first.name())
	}
	loose, errs := ctSkillCoverage(in, text, true)
	if !loose[first.name()] || !loose[second.name()] || len(errs) != 1 {
		t.Errorf("unprefixed mode: covered %v, errors %v; want both covered and one error", loose, errs)
	}
}

// ctIsGroupPrefix reports whether words are the start of some leaf path (a
// bare group, or a group followed by a placeholder).
func ctIsGroupPrefix(in *ctInventory, words []string) bool {
	if len(words) != 1 {
		return false
	}
	_, ok := in.groups[words[0]]
	return ok
}

// ctEnvVarsInSource lists the string literals passed to os.Getenv,
// os.LookupEnv and any extra reader functions in the Go files (tests
// excluded) of dirs.
func ctEnvVarsInSource(t *testing.T, dirs []string, readers ...string) []string {
	t.Helper()
	fns := append([]string{"Getenv", "LookupEnv"}, readers...)
	read := map[string]bool{}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		names, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, n := range names {
			if strings.HasSuffix(n, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(fset, n, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				name := ""
				switch fn := call.Fun.(type) {
				case *ast.Ident:
					name = fn.Name
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				}
				if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING && ctHas(fns, name) {
					s, _ := strconv.Unquote(lit.Value)
					read[s] = true
				}
				return true
			})
		}
	}
	return ctSorted(read)
}

// TestEnvironmentLine prevents the root help's Environment line drifting from
// the variables the code reads. The names come first; the first word that is
// not an upper-case name ends the list, so a description may follow.
func TestEnvironmentLine(t *testing.T) {
	var read []string
	for _, v := range ctEnvVars(t) {
		if !ctHas(ctEnvNotConfig, v) {
			read = append(read, v)
		}
	}
	envNameRe := regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	listed := map[string]bool{}
	for _, l := range strings.Split(ctRunCLI(t, "-h").all(), "\n") {
		if rest, ok := strings.CutPrefix(l, ctEnvPrefix); ok {
			for _, v := range strings.Fields(rest) {
				if !envNameRe.MatchString(v) {
					break
				}
				listed[v] = true
			}
		}
	}
	for v := range listed {
		if !ctHas(read, v) {
			t.Errorf("root help Environment line lists %s, which the code never reads", v)
		}
	}
	for _, v := range read {
		if !listed[v] {
			t.Errorf("root help Environment line lacks %s, which the code reads", v)
		}
	}
}
