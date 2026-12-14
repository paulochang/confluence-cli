// Command cfl is a command-line client for Confluence Cloud. It follows the
// conventions the contract tests pin: help to stdout with exit 0, usage
// errors to stderr with exit 2, strict parsing, -h anywhere, --version, an
// Environment line and no prompts.
package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

//go:embed VERSION
var versionFile string

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

const rootHelp = `cfl: Confluence Cloud CLI. usage: cfl COMMAND [flags]; COMMAND -h shows flags

Commands:
  page find (WORDS... | --cql Q | [--space KEY] [--title T] [--label L]) [--limit 25] [--json]
  page recent [--space KEY] [--mine] [--limit 25] [--json]
  page view PAGE... [--format markdown|stripped|raw] [--max-bytes N] [--body-only] [--json]
  page children PAGE [--depth 1] [--limit 25] [--json]
  page ancestors PAGE [--json]
  page create --title T (--space KEY | --parent PAGE) (--file F|-) [--format markdown|stripped|raw] [--live] [--apply] [--json]
  page update PAGE [--file F|-] [--format raw|stripped|markdown] [--title T] [--message M] [--expected-version N] [--apply] [--json]
  page move PAGE (--parent|--before|--after PAGE) [--apply] [--json]
  page delete PAGE... [--apply] [--json]
  comment list PAGE [--inline] [--limit 25] [--json]
  comment add PAGE (--body TEXT | --file F|-) [--format markdown|stripped|raw] [--apply] [--json]
  attachment list PAGE [--limit 50] [--json]
  attachment download (ID... | --page PAGE [--name GLOB]) [--dir DIR] [--dry-run] [--force] [--json]
  attachment upload PAGE FILE [--replace] [--message M] [--minor] [--apply] [--json]
  label list PAGE [--limit 25] [--json]
  label add|remove PAGE LABEL... [--apply] [--json]
  api search WORDS... [--method M] [--limit 20] [--json]
  api describe METHOD PATH [--json]
  api get PATH [--max-bytes N]
  api post|put|delete PATH [--body JSON|@file|-] [--dry-run] [--json]
  space list [--type global|personal] [--limit 25] [--json]
  check [--json] [--url U] [--email E] [--token-stdin]
  login --url U --email E --token-stdin
  version
Commands that connect also take --insecure, --ca-file FILE.

Environment: CONFLUENCE_URL CONFLUENCE_EMAIL CONFLUENCE_TOKEN CFL_CONFIG
CONFLUENCE_* only without a login. Config default: ~/.config/cfl/config.json
`

// usageError is a mistyped command line: exit 2, hint to the right -h.
type usageError struct{ msg, hint string }

func (e usageError) Error() string { return e.msg + " (see: " + e.hint + ")" }

// leafDef is one runnable command.
type leafDef struct {
	short   string // one line, shown in the group's help
	help    string // usage line and trailer lines, flags are added from the FlagSet
	flags   func(fs *flag.FlagSet, o *options)
	offline bool // never connects: no --insecure, no --ca-file
	minArgs int
	maxArgs int // -1: any number
	run     func(c *ctx, o *options, args []string) error
}

// options holds the parsed flags of a leaf.
type options struct {
	json     bool
	bodyOnly bool
	limit    int
	typ      string
	format   string
	maxBytes optInt
	cql      string
	space    string
	title    string
	label    string
	mine     bool
	depth    int
	inline   bool
	page     string
	name     string
	dir      string
	dryRun   bool
	apply    bool
	file     string
	parent   string
	live     bool
	message  string
	expVer   optInt
	ttl      optString
	method   string
	body     optString
	force    bool
	replace  bool
	minor    bool
	before   string
	after    string
	siteURL  optString // check, login: --url
	email    optString // check, login: --email
	tokenIn  bool      // check, login: --token-stdin
	insecure bool      // every command that connects
	caFile   string    // every command that connects
}

// clientOptions are the base TLS options of every client. Empty in production:
// --insecure and --ca-file are added on top of them (ctx.tlsOptions). Tests set
// a CA file here for their TLS media host.
var clientOptions client.Options

// ctx is one command's world: where it prints and, built on first use, its
// API client. Usage errors never reach api(), so they do no work.
type ctx struct {
	out, err io.Writer

	cl    *client.Client
	clErr error
	built bool

	insecure bool   // --insecure of this command
	caFile   string // --ca-file of this command
	warned   bool
}

// tlsOptions are the client's TLS options: the base ones plus this command's
// --insecure and --ca-file.
func (c *ctx) tlsOptions() client.Options {
	o := clientOptions
	if c.insecure {
		o.Insecure = true
	}
	if c.caFile != "" {
		o.CAFile = c.caFile
	}
	return o
}

// newClient builds the client for cfg with this command's TLS options.
// --insecure warns once on stderr, and only once a client exists.
func (c *ctx) newClient(cfg *config.Config) (*client.Client, error) {
	cl, err := client.New(cfg, c.tlsOptions())
	if err == nil && c.insecure && !c.warned {
		c.warned = true
		fmt.Fprintln(c.err, "warning: --insecure: TLS certificates are not verified, so the credentials can be intercepted; prefer --ca-file")
	}
	return cl, err
}

// tlsFlags registers --insecure and --ca-file on a leaf that connects.
func tlsFlags(fs *flag.FlagSet, o *options) {
	fs.BoolVar(&o.insecure, "insecure", false, "skip TLS verification (unsafe)")
	fs.StringVar(&o.caFile, "ca-file", "", "extra CA bundle `FILE` (PEM)")
}

// api loads the configuration (a keychain login first, else CONFLUENCE_*) and
// builds the client once per command.
func (c *ctx) api() (*client.Client, error) {
	if !c.built {
		c.built = true
		cfg, err := config.Load()
		if err != nil {
			c.clErr = err
		} else {
			c.cl, c.clErr = c.newClient(cfg)
		}
	}
	return c.cl, c.clErr
}

// leaves are keyed by the full command path ("space list").
var leaves = map[string]leafDef{
	"version": {
		short:   "print the version",
		offline: true,
		help:    "usage: cfl version\nPrint the version, the same as cfl --version.\n",
		flags:   func(fs *flag.FlagSet, o *options) {},
		maxArgs: 0,
		run: func(c *ctx, _ *options, _ []string) error {
			printVersion(c)
			return nil
		},
	},
	"check":       checkLeaf,
	"login":       loginLeaf,
	"space list":  spaceListLeaf,
	"page view":   pageViewLeaf,
	"page find":   pageFindLeaf,
	"page recent": pageRecentLeaf,

	"page children":       pageChildrenLeaf,
	"page ancestors":      pageAncestorsLeaf,
	"page create":         pageCreateLeaf,
	"page update":         pageUpdateLeaf,
	"page move":           pageMoveLeaf,
	"page delete":         pageDeleteLeaf,
	"comment list":        commentListLeaf,
	"comment add":         commentAddLeaf,
	"attachment list":     attachmentListLeaf,
	"attachment download": attachmentDownloadLeaf,
	"attachment upload":   attachmentUploadLeaf,
	"label list":          labelListLeaf,
	"label add":           labelAddLeaf,
	"label remove":        labelRemoveLeaf,
	"api search":          apiSearchLeaf,
	"api describe":        apiDescribeLeaf,
	"api get":             apiGetLeaf,
	"api post":            apiPostLeaf,
	"api put":             apiPutLeaf,
	"api delete":          apiDeleteLeaf,
}

// trailers are the help lines after the flags, per leaf.
var trailers = map[string]string{
	"version":     "Environment: none\n",
	"check":       checkTrailer,
	"login":       loginTrailer,
	"space list":  spaceListTrailer,
	"page view":   pageViewTrailer,
	"page find":   pageFindTrailer,
	"page recent": pageRecentTrailer,

	"page children":       pageChildrenTrailer,
	"page ancestors":      pageAncestorsTrailer,
	"page create":         pageCreateTrailer,
	"page update":         pageUpdateTrailer,
	"page move":           pageMoveTrailer,
	"page delete":         pageDeleteTrailer,
	"comment list":        commentListTrailer,
	"comment add":         commentAddTrailer,
	"attachment list":     attachmentListTrailer,
	"attachment download": attachmentDownloadTrailer,
	"attachment upload":   attachmentUploadTrailer,
	"label list":          labelListTrailer,
	"label add":           labelAddTrailer,
	"label remove":        labelRemoveTrailer,
	"api search":          apiSearchTrailer,
	"api describe":        apiDescribeTrailer,
	"api get":             apiGetTrailer,
	"api post":            apiWriteTrailer,
	"api put":             apiWriteTrailer,
	"api delete":          apiWriteTrailer,
}

// groupChildren lists the subcommand names of a group, sorted.
func groupChildren(group string) []string {
	var out []string
	for k := range leaves {
		if rest, ok := strings.CutPrefix(k, group+" "); ok {
			out = append(out, rest)
		}
	}
	sort.Strings(out)
	return out
}

// groupHelp is the help of a command group.
func groupHelp(group string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: cfl %s COMMAND [flags]; cfl %s COMMAND -h shows a command's flags.\n\nCommands:\n", group, group)
	names := groupChildren(group)
	width := 0
	for _, name := range names {
		width = max(width, len(name))
	}
	for _, name := range names {
		fmt.Fprintf(&b, "  %-*s %s\n", width, name, leaves[group+" "+name].short)
	}
	return b.String()
}

func printVersion(c *ctx) {
	fmt.Fprintf(c.out, "cfl %s\n", strings.TrimSpace(versionFile))
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command line and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	err := dispatch(&ctx{out: stdout, err: stderr}, args)
	var ue usageError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &ue):
		fmt.Fprintln(stderr, "error: "+ue.Error())
		return exitUsage
	case errors.Is(err, errUsageShown):
		return exitUsage
	case errors.Is(err, errReported):
		return exitFailure
	default:
		fmt.Fprintln(stderr, "error: "+err.Error())
		return exitFailure
	}
}

// errReported means the failures were already printed, one `error:` line each
// (a batch command); only the exit code is left.
var errReported = errors.New("failures reported")

// errUsageShown means help was already printed to stderr for a usage error.
var errUsageShown = errors.New("usage shown")

// wantsHelp reports -h or --help before a "--" terminator.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" || a == "-help" {
			return true
		}
	}
	return false
}

// topNames are the first words of every command, sorted: the valid names at
// the root.
func topNames() []string {
	seen := map[string]bool{"help": true}
	for k := range leaves {
		seen[strings.Fields(k)[0]] = true
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func dispatch(c *ctx, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(c.err, rootHelp)
		return errUsageShown
	}
	name, rest := args[0], args[1:]
	if name == "help" {
		// cfl help PATH... is cfl PATH... -h.
		if len(rest) == 0 {
			fmt.Fprint(c.out, rootHelp)
			return nil
		}
		return dispatch(c, append(append([]string{}, rest...), "-h"))
	}
	if len(args) >= 2 {
		if _, ok := leaves[args[0]+" "+args[1]]; ok {
			name, rest = args[0]+" "+args[1], args[2:]
		}
	}
	if def, ok := leaves[name]; ok {
		if wantsHelp(rest) {
			fmt.Fprint(c.out, leafHelp(name, def))
			return nil
		}
		var o options
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		def.flags(fs, &o)
		if !def.offline {
			tlsFlags(fs, &o)
		}
		pos, err := parseInterleaved(fs, rest)
		if err != nil {
			return usageError{err.Error(), "cfl " + name + " -h"}
		}
		emptyCA := false
		fs.Visit(func(f *flag.Flag) { emptyCA = emptyCA || (f.Name == "ca-file" && f.Value.String() == "") })
		if emptyCA {
			return usageError{"--ca-file needs a file", "cfl " + name + " -h"}
		}
		if len(pos) < def.minArgs || (def.maxArgs >= 0 && len(pos) > def.maxArgs) {
			return usageError{fmt.Sprintf("%s takes %s, got %d", name, arity(def), len(pos)), "cfl " + name + " -h"}
		}
		c.insecure, c.caFile = o.insecure, o.caFile
		return def.run(c, &o, pos)
	}
	if len(groupChildren(name)) > 0 {
		switch {
		case len(rest) == 0:
			fmt.Fprint(c.err, groupHelp(name))
			return errUsageShown
		case wantsHelp(rest[:1]) || rest[0] == "help":
			fmt.Fprint(c.out, groupHelp(name))
			return nil
		}
		return usageError{fmt.Sprintf("unknown command %q; valid: %s", name+" "+rest[0], strings.Join(groupChildren(name), ", ")), "cfl " + name + " -h"}
	}
	if strings.HasPrefix(name, "-") {
		if wantsHelp(args) {
			fmt.Fprint(c.out, rootHelp)
			return nil
		}
		if name == "--version" {
			printVersion(c)
			return nil
		}
	}
	return usageError{fmt.Sprintf("unknown command %q; valid: %s", name, strings.Join(topNames(), ", ")), "cfl -h"}
}

func arity(d leafDef) string {
	switch {
	case d.maxArgs < 0:
		return fmt.Sprintf("at least %d argument(s)", d.minArgs)
	case d.minArgs == d.maxArgs:
		return fmt.Sprintf("%d argument(s)", d.maxArgs)
	}
	return fmt.Sprintf("%d to %d arguments", d.minArgs, d.maxArgs)
}

// parseInterleaved parses flags and positionals in any order. A "--" ends the
// flags: everything after it is positional. Anything the FlagSet rejects is a
// usage error; nothing is skipped.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return nil, convertFlagError(err)
		}
		consumed := len(args) - fs.NArg()
		rest := fs.Args()
		if consumed > 0 && args[consumed-1] == "--" {
			return append(pos, rest...), nil
		}
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	return pos, nil
}

// convertFlagError turns the flag package's messages into ours.
func convertFlagError(err error) error {
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "flag provided but not defined: "); ok {
		return fmt.Errorf("unknown flag %q", "-"+name)
	}
	if rest, ok := strings.CutPrefix(msg, "flag needs an argument: "); ok {
		return fmt.Errorf("flag %s needs a value", "--"+strings.TrimPrefix(rest, "-"))
	}
	return err
}

// leafHelp prints the usage line, one line per flag, then the trailer lines.
func leafHelp(name string, d leafDef) string {
	var b strings.Builder
	b.WriteString(d.help)
	var o options
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	d.flags(fs, &o)
	var lefts, usages []string
	fs.VisitAll(func(f *flag.Flag) {
		if hiddenFlag(fs, f) {
			return
		}
		val, usage := flag.UnquoteUsage(f)
		left := "--" + f.Name
		if val != "" && !isBool(f) {
			left += " " + val
		}
		lefts, usages = append(lefts, left), append(usages, usage)
	})
	width := 15 // descriptions line up; wider than 15 only when a flag needs it
	for _, l := range lefts {
		width = max(width, len(l))
	}
	for i, l := range lefts {
		fmt.Fprintf(&b, "  %s%s%s\n", l, strings.Repeat(" ", width+2-len(l)), usages[i])
	}
	b.WriteString(trailers[name])
	return b.String()
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// optInt is an int flag that remembers whether it was given.
type optInt struct {
	set bool
	n   int
}

func (v *optInt) String() string { return "" }
func (v *optInt) Set(s string) error {
	n, err := strconv.Atoi(s)
	if err != nil {
		return errors.New("parse error")
	}
	v.n, v.set = n, true
	return nil
}
