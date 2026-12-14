// Command cfl is a command-line client for Confluence Cloud. This scaffold has
// no Confluence commands yet; it follows the conventions the contract tests
// pin: help to stdout with exit 0, usage errors to stderr with exit 2, strict
// parsing, -h anywhere, --version, an Environment line and no prompts.
package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

//go:embed VERSION
var versionFile string

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

const rootHelp = `cfl: read Confluence Cloud from the command line.
usage: cfl COMMAND [flags]; cfl COMMAND -h shows a command's flags.

Commands:
  version   print the version

Environment: none
`

// usageError is a mistyped command line: exit 2, hint to the right -h.
type usageError struct{ msg, hint string }

func (e usageError) Error() string { return e.msg + " (see: " + e.hint + ")" }

// leafDef is one runnable command.
type leafDef struct {
	help    string // usage line and trailer lines, flags are added from the FlagSet
	flags   func(fs *flag.FlagSet, o *options)
	minArgs int
	maxArgs int // -1: any number
	run     func(c *ctx, o *options, args []string) error
}

// options holds the parsed flags of a leaf. No leaf has flags yet.
type options struct{}

type ctx struct{ out, err io.Writer }

var leaves = map[string]leafDef{
	"version": {
		help:    "usage: cfl version\nPrint the version, the same as cfl --version.\n",
		flags:   func(fs *flag.FlagSet, o *options) {},
		maxArgs: 0,
		run: func(c *ctx, _ *options, _ []string) error {
			printVersion(c)
			return nil
		},
	},
}

// trailers are the help lines after the flags, per leaf.
var trailers = map[string]string{
	"version": "Environment: none\n",
}

func printVersion(c *ctx) {
	fmt.Fprintf(c.out, "cfl %s\n", strings.TrimSpace(versionFile))
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command line and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	err := dispatch(&ctx{stdout, stderr}, args)
	var ue usageError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &ue):
		fmt.Fprintln(stderr, "error: "+ue.Error())
		return exitUsage
	case errors.Is(err, errUsageShown):
		return exitUsage
	default:
		fmt.Fprintln(stderr, "error: "+err.Error())
		return exitFailure
	}
}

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

func dispatch(c *ctx, args []string) error {
	if len(args) == 0 {
		fmt.Fprint(c.err, rootHelp)
		return errUsageShown
	}
	name := args[0]
	if def, ok := leaves[name]; ok {
		rest := args[1:]
		if wantsHelp(rest) {
			fmt.Fprint(c.out, leafHelp(name, def))
			return nil
		}
		var o options
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		def.flags(fs, &o)
		pos, err := parseInterleaved(fs, rest)
		if err != nil {
			return usageError{err.Error(), "cfl " + name + " -h"}
		}
		if len(pos) < def.minArgs || (def.maxArgs >= 0 && len(pos) > def.maxArgs) {
			return usageError{fmt.Sprintf("%s takes %s, got %d", name, arity(def), len(pos)), "cfl " + name + " -h"}
		}
		return def.run(c, &o, pos)
	}
	if wantsHelp(args) {
		fmt.Fprint(c.out, rootHelp)
		return nil
	}
	switch name {
	case "help":
		fmt.Fprint(c.out, rootHelp)
		return nil
	case "--version":
		printVersion(c)
		return nil
	}
	return usageError{fmt.Sprintf("unknown command %q", name), "cfl -h"}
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
	fs.VisitAll(func(f *flag.Flag) {
		val, usage := flag.UnquoteUsage(f)
		left := "--" + f.Name
		if val != "" && !isBool(f) {
			left += " " + val
		}
		fmt.Fprintf(&b, "  %-14s %s\n", left, usage)
	})
	b.WriteString(trailers[name])
	return b.String()
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}
