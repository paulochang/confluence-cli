package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
)

const (
	defaultAPIMaxBytes = 65536
	maxAPIBody         = 10 << 20 // the largest request body, from a file or stdin
)

const apiGetTrailer = `PATH is a site-relative path starting /wiki/ (it may carry a query string),
never a URL; no .. segment, no %2e, %2f or %5c. The body is printed as received.
Environment: see cfl -h
`

const apiWriteTrailer = `PATH as for api get. --body is JSON text, @FILE or - for stdin, checked before
anything is sent. The request is SENT unless --dry-run; with --json the dry
run is one line: dryRun,method,path,body.
Environment: see cfl -h
`

var apiGetLeaf = leafDef{
	short: "send a GET to a /wiki/ path",
	help: `usage: cfl api get PATH [--max-bytes 65536]
Print the response body of GET PATH, cut at --max-bytes (0 for no cut).
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.Var(&o.maxBytes, "max-bytes", "cut the body after `N` bytes (default 65536, 0 = no cut)")
	},
	minArgs: 1,
	maxArgs: 1,
	run:     runAPIGet,
}

func apiWriteLeaf(method string) leafDef {
	verb := strings.ToLower(method)
	return leafDef{
		short: "send a " + method + " to a /wiki/ path",
		help: "usage: cfl api " + verb + " PATH [--body JSON|@file|-] [--dry-run] [--json]\n" +
			"Send " + method + " PATH and print the response body. Sent unless --dry-run.\n",
		flags: func(fs *flag.FlagSet, o *options) {
			fs.Var(&o.body, "body", "request body: `JSON`, @file or - for stdin (default: none)")
			fs.BoolVar(&o.dryRun, "dry-run", false, "print the request and send nothing")
			fs.BoolVar(&o.json, "json", false, "with --dry-run, print the request as one JSON line")
		},
		minArgs: 1,
		maxArgs: 1,
		run: func(c *ctx, o *options, args []string) error {
			return runAPIWrite(c, o, method, args[0])
		},
	}
}

var (
	apiPostLeaf   = apiWriteLeaf("POST")
	apiPutLeaf    = apiWriteLeaf("PUT")
	apiDeleteLeaf = apiWriteLeaf("DELETE")
)

// apiTarget checks PATH; a refused one is a usage error and sends nothing.
func apiTarget(leaf, target string) error {
	if _, _, err := client.SplitAPIPath(target); err != nil {
		return usageError{err.Error(), "cfl " + leaf + " -h"}
	}
	return nil
}

func runAPIGet(c *ctx, o *options, args []string) error {
	if o.maxBytes.set && o.maxBytes.n < 0 {
		return usageError{"--max-bytes must be 0 or more", "cfl api get -h"}
	}
	limit := defaultAPIMaxBytes
	if o.maxBytes.set {
		limit = o.maxBytes.n
	}
	if err := apiTarget("api get", args[0]); err != nil {
		return err
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	data, err := cl.Raw("GET", args[0], nil)
	if err != nil {
		return apiError(args[0], err)
	}
	body := string(bytes.TrimRight(data, "\r\n"))
	if body == "" {
		return nil
	}
	body, n, cut := cutBody(body, limit)
	fmt.Fprint(c.out, body)
	if !strings.HasSuffix(body, "\n") {
		fmt.Fprintln(c.out)
	}
	if cut {
		fmt.Fprintf(c.err, "warning: body cut at %d bytes\n", n)
		fmt.Fprintln(c.err, "more: --max-bytes 0")
	}
	return nil
}

// apiError points a 2xx answer that is not JSON at the download command.
func apiError(target string, err error) error {
	var ce *client.Error
	if !errors.As(err, &ce) && strings.Contains(err.Error(), "response is not JSON") &&
		strings.Contains(target, "/download") {
		return fmt.Errorf("%w (use cfl attachment download)", err)
	}
	return err
}

// readAPIBody turns --body into compact, checked JSON: text as given, @FILE or
// - for stdin. Anything wrong is a usage error, so nothing is sent.
func readAPIBody(leaf, src string) ([]byte, error) {
	fail := func(msg string) ([]byte, error) { return nil, usageError{"--body " + msg, "cfl " + leaf + " -h"} }
	var raw []byte
	switch {
	case src == "-" || strings.HasPrefix(src, "@"):
		var r io.Reader = os.Stdin
		if src != "-" {
			f, err := os.Open(src[1:])
			if err != nil {
				return fail(err.Error())
			}
			defer f.Close()
			r = f
		}
		b, err := io.ReadAll(io.LimitReader(r, maxAPIBody+1))
		if err != nil {
			return fail(err.Error())
		}
		if len(b) > maxAPIBody {
			return fail("is over 10 MiB")
		}
		raw = b
	default:
		raw = []byte(src)
	}
	var one bytes.Buffer
	if err := json.Compact(&one, raw); err != nil {
		return fail("is not valid JSON: " + err.Error())
	}
	return one.Bytes(), nil
}

func runAPIWrite(c *ctx, o *options, method, target string) error {
	leaf := "api " + strings.ToLower(method)
	if err := apiTarget(leaf, target); err != nil {
		return err
	}
	var body []byte
	if o.body.set {
		b, err := readAPIBody(leaf, o.body.s)
		if err != nil {
			return err
		}
		body = b
	}
	if o.dryRun {
		path, q, _ := client.SplitAPIPath(target)
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		if o.json {
			rec := struct {
				DryRun bool            `json:"dryRun"`
				Method string          `json:"method"`
				Path   string          `json:"path"`
				Body   json.RawMessage `json:"body,omitempty"`
			}{true, method, path, body}
			b, err := json.Marshal(rec)
			if err != nil {
				return err
			}
			fmt.Fprintf(c.out, "%s\n", b)
		} else if body != nil {
			fmt.Fprintf(c.out, "would %s %s (%d bytes)\n%s\n", method, path, len(body), body)
		} else {
			fmt.Fprintf(c.out, "would %s %s\n", method, path)
		}
		fmt.Fprintln(c.err, "dry run: drop --dry-run to send")
		return nil
	}
	cl, err := c.api()
	if err != nil {
		return err
	}
	data, err := cl.Raw(method, target, body)
	if err != nil {
		return apiError(target, err)
	}
	if out := bytes.TrimRight(data, "\r\n"); len(bytes.TrimSpace(out)) > 0 {
		fmt.Fprintf(c.out, "%s\n", out)
		return nil
	}
	path, _, _ := client.SplitAPIPath(target)
	pj, err := json.Marshal(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.out, "{\"method\":%q,\"path\":%s,\"ok\":true}\n", method, pj)
	return nil
}

// optString is a string flag that remembers whether it was given, so an
// empty --body is refused as bad JSON instead of meaning "no body".
type optString struct {
	set bool
	s   string
}

func (v *optString) String() string { return v.s }
func (v *optString) Set(s string) error {
	v.s, v.set = s, true
	return nil
}
