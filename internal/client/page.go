package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const (
	// MaxPageSize is the largest `limit` a single request asks for.
	MaxPageSize = 250
	// MaxRequests is the hard cap on requests per List call.
	MaxRequests = 200
)

// Page is the outcome of List.
type Page struct {
	Results []json.RawMessage
	// More reports that the server has items beyond Results (a `more:` hint
	// for the caller): another page exists, or the request cap was reached.
	More bool
	// Requests is how many HTTP requests the call made.
	Requests int
	// Total is the server's own count of all matches (v1 search `totalSize`),
	// 0 when the endpoint does not send one (v2 lists).
	Total int
}

// List GETs a collection and follows its cursor. Response shape, confirmed by
// the 2026-12-14 probe (docs/confluence-probe-2026-12-14.md) for v2 lists:
//
//	{"results":[...],"_links":{"next":"/wiki/api/v2/<path>?<query>&cursor=<opaque>","base":"https://<site>/wiki"}}
//
// v1 search has the same `results` and `_links.next`, plus `totalSize`; its
// next is `/rest/api/search?next=true&cursor=...` (no /wiki prefix, and the
// sanitised fixture shows cql and start in it), which only matters to what is
// ignored: everything but the cursor. pageSize is the API's default page size
// for the endpoint (25; attachments 50). limit is what the caller wants:
//
//   - limit == pageSize sends no `limit` parameter (the API default);
//   - 0 < limit < pageSize sends limit=N; limit > pageSize sends the explicit
//     larger value, at most MaxPageSize per request, and follows the cursor
//     until limit items are collected;
//   - limit == 0 means everything: limit=250 (the API maximum) on every
//     request, follow the cursor to the end, at most MaxRequests requests
//     (then More is true).
//
// From _links.next ONLY the `cursor` value is used. The next request goes to
// the configured origin, our own path and the original query plus that
// cursor, so a foreign or absolute next URL is never requested and the
// credentials cannot follow it.
func (c *Client) List(path string, query url.Values, limit, pageSize int) (*Page, error) {
	if limit < 0 {
		return nil, errors.New("limit must be 0 or more")
	}
	if pageSize <= 0 {
		pageSize = 25
	}
	pg := &Page{}
	cursor, seen := "", map[string]bool{}
	for pg.Requests < MaxRequests {
		q := url.Values{}
		for k, v := range query {
			q[k] = append([]string(nil), v...)
		}
		q.Del("limit")
		q.Del("cursor")
		if limit == 0 {
			q.Set("limit", fmt.Sprint(MaxPageSize))
		} else if want := min(limit-len(pg.Results), MaxPageSize); want != pageSize {
			q.Set("limit", fmt.Sprint(want))
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var env struct {
			Results   *[]json.RawMessage `json:"results"`
			TotalSize int                `json:"totalSize"`
			Links     struct {
				Next string `json:"next"`
			} `json:"_links"`
		}
		pg.Requests++
		if err := c.Do("GET", path, q, nil, &env); err != nil {
			return nil, err
		}
		if env.Results == nil {
			return nil, fmt.Errorf("confluence: GET %s: response has no results array", path)
		}
		pg.Results = append(pg.Results, *env.Results...)
		pg.Total = env.TotalSize
		next := env.Links.Next
		if limit > 0 && len(pg.Results) >= limit {
			pg.More = len(pg.Results) > limit || next != ""
			pg.Results = pg.Results[:limit]
			return pg, nil
		}
		if next == "" {
			return pg, nil
		}
		cur, err := cursorOf(next)
		if err != nil {
			return nil, fmt.Errorf("confluence: GET %s: %w", path, err)
		}
		if seen[cur] {
			return nil, fmt.Errorf("confluence: GET %s: paging loop (the same cursor came back)", path)
		}
		seen[cur] = true
		cursor = cur
	}
	pg.More = true // the request cap, with a next page still pending
	return pg, nil
}

// cursorOf extracts the cursor query value of a next link, and nothing else.
func cursorOf(next string) (string, error) {
	u, err := url.Parse(next)
	if err != nil {
		return "", errors.New("unusable next link")
	}
	cur := u.Query().Get("cursor")
	if cur == "" {
		return "", errors.New("next link without a cursor")
	}
	return cur, nil
}

// PageURL is the browser URL of a page or space: the configured origin, then
// /wiki, then the relative `_links.webui` (which is relative to
// `_links.base`, i.e. <site>/wiki, not to the site root; confirmed by the
// 2026-12-14 probe). An empty webui gives "".
func PageURL(origin, webui string) string {
	if webui == "" {
		return ""
	}
	return strings.TrimRight(origin, "/") + "/wiki" + webui
}

// User is the account behind the credentials, from v1 user/current.
type User struct {
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	PublicName  string `json:"publicName"`
}

// Name is the display name, falling back to the public name.
func (u User) Name() string {
	if u.DisplayName != "" {
		return u.DisplayName
	}
	return u.PublicName
}

// CurrentUser reads GET /wiki/rest/api/user/current, the cheapest read that
// proves the email and token work. Like every request it may switch the
// client to the gateway route; ask Gateway() afterwards.
func (c *Client) CurrentUser() (User, error) {
	var u User
	if err := c.Do("GET", "/wiki/rest/api/user/current", nil, nil, &u); err != nil {
		return User{}, err
	}
	return u, nil
}
