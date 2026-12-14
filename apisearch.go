package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/paulochang/confluence-cli/internal/apispec"
	"github.com/paulochang/confluence-cli/internal/client"
)

const defaultSearchLimit = 20

// wrappers names the cfl command that wraps an endpoint, so describe can
// point at the safer command. Keys are "METHOD /template/path" as in the
// index; a test checks that each exists there and each command is a leaf.
var wrappers = map[string]string{
	"GET /wiki/api/v2/spaces":                                                  "space list",
	"GET /wiki/api/v2/pages/{id}":                                              "page view",
	"GET /wiki/api/v2/pages/{id}/direct-children":                              "page children",
	"GET /wiki/api/v2/pages/{id}/descendants":                                  "page children",
	"GET /wiki/api/v2/pages/{id}/ancestors":                                    "page ancestors",
	"GET /wiki/api/v2/pages/{id}/footer-comments":                              "comment list",
	"GET /wiki/api/v2/pages/{id}/inline-comments":                              "comment list",
	"GET /wiki/api/v2/pages/{id}/attachments":                                  "attachment list",
	"GET /wiki/api/v2/attachments/{id}":                                        "attachment download",
	"GET /wiki/rest/api/content/{id}/child/attachment/{attachmentId}/download": "attachment download",
	"GET /wiki/api/v2/pages/{id}/labels":                                       "label list",
	"GET /wiki/rest/api/search":                                                "page find",
}

const apiSearchTrailer = `Matches every WORD in the path, summary, operationId or a tag, offline.
JSON fields: method,path,summary,operationId,tags,deprecated
Environment: none
`

const apiDescribeTrailer = `PATH may be a template (/wiki/api/v2/pages/{id}) or a concrete path. Offline.
JSON fields: method,path,summary,operationId,tags,deprecated,params,body,wrappedBy,spec
Environment: none
`

var apiSearchLeaf = leafDef{
	offline: true,
	short:   "find endpoints in the bundled specs",
	help: `usage: cfl api search WORDS... [--method M] [--limit 20] [--json]
List endpoints (METHOD, PATH, summary) matching all WORDS, best first.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.StringVar(&o.method, "method", "", "only operations of this HTTP `METHOD`")
		fs.IntVar(&o.limit, "limit", defaultSearchLimit, "show at most `N` endpoints, 0 for all")
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 1,
	maxArgs: -1,
	run:     runAPISearch,
}

var apiDescribeLeaf = leafDef{
	offline: true,
	short:   "show parameters and body of an endpoint",
	help: `usage: cfl api describe METHOD PATH [--json]
Show the summary, parameters and request body of one endpoint.
`,
	flags: func(fs *flag.FlagSet, o *options) {
		fs.BoolVar(&o.json, "json", false, "print one compact JSON line")
	},
	minArgs: 2,
	maxArgs: 2,
	run:     runAPIDescribe,
}

// These two never call c.api(): no configuration, no credentials, no request.
func runAPISearch(c *ctx, o *options, terms []string) error {
	if o.limit < 0 {
		return usageError{"--limit must be 0 or more", "cfl api search -h"}
	}
	ix, err := apispec.Load()
	if err != nil {
		return err
	}
	hits := ix.Search(terms, o.method)
	if len(hits) == 0 {
		return errors.New("no endpoint matches; try fewer or other words")
	}
	more := o.limit > 0 && len(hits) > o.limit
	if more {
		hits = hits[:o.limit]
	}
	if o.json {
		type row struct {
			Method      string   `json:"method"`
			Path        string   `json:"path"`
			Summary     string   `json:"summary"`
			OperationID string   `json:"operationId"`
			Tags        []string `json:"tags"`
			Deprecated  bool     `json:"deprecated"`
		}
		rows := make([]row, len(hits))
		for i, h := range hits {
			rows[i] = row{h.Method, h.Path, h.Summary, h.OperationID, h.Tags, h.Deprecated}
		}
		if err := writeJSON(c.out, rows); err != nil {
			return err
		}
	} else {
		for _, h := range hits {
			s := h.Summary
			if h.Deprecated {
				s += " (deprecated)"
			}
			fmt.Fprintf(c.out, "%s\t%s\t%s\n", h.Method, tsvField(h.Path), tsvField(s))
		}
	}
	if more {
		fmt.Fprintln(c.err, "more: --limit 0")
	}
	return nil
}

func runAPIDescribe(c *ctx, o *options, args []string) error {
	method := strings.ToUpper(args[0])
	path, _, err := client.SplitAPIPath(args[1])
	if err != nil {
		return usageError{err.Error(), "cfl api describe -h"}
	}
	ix, err := apispec.Load()
	if err != nil {
		return err
	}
	op, have := ix.Lookup(method, path)
	if op == nil {
		if len(have) > 0 {
			return fmt.Errorf("%s has no %s operation, only %s", path, method, strings.Join(have, ", "))
		}
		return fmt.Errorf("no endpoint %s %s in the index (find it with cfl api search)", method, path)
	}
	spec := ix.Specs[op.Spec]
	wrap := wrappers[op.Method+" "+op.Path]
	if o.json {
		b, err := json.Marshal(map[string]any{"method": op.Method, "path": op.Path, "summary": op.Summary,
			"operationId": op.OperationID, "tags": op.Tags, "deprecated": op.Deprecated,
			"params": op.Params, "body": op.Body, "wrappedBy": wrap,
			"spec": map[string]string{"name": spec.Name, "version": spec.Version, "date": spec.Date}})
		if err != nil {
			return err
		}
		return writeJSON(c.out, json.RawMessage(b))
	}
	w := c.out
	fmt.Fprintf(w, "%s %s\n", op.Method, op.Path)
	if op.Summary != "" {
		fmt.Fprintf(w, "summary: %s\n", oneLine(op.Summary))
	}
	if op.OperationID != "" {
		fmt.Fprintf(w, "operationId: %s\n", op.OperationID)
	}
	if len(op.Tags) > 0 {
		fmt.Fprintf(w, "tags: %s\n", strings.Join(op.Tags, ", "))
	}
	if op.Deprecated {
		fmt.Fprintln(w, "deprecated: yes")
	}
	fmt.Fprintf(w, "spec: %s %s (downloaded %s)\n", spec.Name, spec.Version, spec.Date)
	if wrap != "" {
		fmt.Fprintf(w, "wrapped by: cfl %s (prefer it to the raw endpoint)\n", wrap)
	}
	if len(op.Params) > 0 {
		fmt.Fprintln(w, "parameters (in, name, required, type):")
		for _, p := range op.Params {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", p.In, p.Name, yesNo(p.Required), orDash(p.Type))
		}
	}
	if b := op.Body; b != nil {
		req := "optional"
		if b.Required {
			req = "required"
		}
		fmt.Fprintf(w, "body: %s, %s, %s\n", orDash(b.ContentType), orDash(b.Schema), req)
		if len(b.Props) > 0 {
			fmt.Fprintln(w, "body properties (name, required, type):")
			for _, p := range b.Props {
				fmt.Fprintf(w, "%s\t%s\t%s\n", p.Name, yesNo(p.Required), orDash(p.Type))
			}
		}
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
