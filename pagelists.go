package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/paulochang/confluence-cli/internal/client"
)

// onePage resolves the single PAGE argument of a command to a page id. A bad
// PAGE is a usage error before any request; KEY:Title takes the resolver's
// requests. hint is the command's -h line.
func onePage(c *ctx, hint, arg string) (string, error) {
	site := func() (string, error) {
		cl, err := c.api()
		if err != nil {
			return "", err
		}
		return cl.Site(), nil
	}
	ref, err := parsePageRef(arg, site)
	var ru refUsage
	if errors.As(err, &ru) {
		return "", usageError{ru.Error(), hint}
	}
	if err != nil {
		return "", err
	}
	if _, err := c.api(); err != nil {
		return "", err
	}
	id, err := newResolver(c).resolve(ref)
	if err != nil {
		return "", fmt.Errorf("%s: %w", ref.raw, err)
	}
	return id, nil
}

// pageSub is the path of a v2 sub-resource of a page.
func pageSub(id, sub string) string {
	return "/wiki/api/v2/pages/" + url.PathEscape(id) + "/" + sub
}

// notFoundPage turns a 404 into the one message every page command uses.
func notFoundPage(id string, err error) error {
	if isNotFound(err) {
		return fmt.Errorf("page %s not found or not visible to this account", id)
	}
	return err
}

// listPage runs one page sub-list: the GET (with its cursor paging), the 404
// message, and decoding every result into T. more says the server has more.
func listPage[T any](c *ctx, id, sub string, q url.Values, limit, pageSize int) (recs []T, more bool, err error) {
	cl, err := c.api()
	if err != nil {
		return nil, false, err
	}
	pg, err := cl.List(pageSub(id, sub), q, limit, pageSize)
	if err != nil {
		return nil, false, notFoundPage(id, err)
	}
	recs = make([]T, 0, len(pg.Results))
	for _, raw := range pg.Results {
		var r T
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, false, fmt.Errorf("confluence: unreadable %s entry in the response: %w", sub, err)
		}
		recs = append(recs, r)
	}
	return recs, pg.More, nil
}

// printList prints recs as JSON or, when there are any, as TSV, then the
// stderr status of a list.
func printList[T any](c *ctx, o *options, recs []T, more bool, header []string, row func(T) []string) error {
	switch {
	case o.json:
		if err := writeJSON(c.out, recs); err != nil {
			return err
		}
	case len(recs) > 0:
		rows := make([][]string, len(recs))
		for i, r := range recs {
			rows[i] = row(r)
		}
		writeTSV(c.out, header, rows)
	}
	listStatus(c.err, len(recs), more, o.limit, client.MaxRequests)
	return nil
}
