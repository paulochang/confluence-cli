package main

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/paulochang/confluence-cli/internal/client"
	"github.com/paulochang/confluence-cli/internal/config"
)

// pageRef is a parsed PAGE argument: an id, or a space key and a title still to
// be looked up. Parsing never makes a request.
type pageRef struct {
	raw          string
	id           string
	space, title string
	folder       bool // a folder URL (only parseParentRef makes one)
}

// refUsage is a PAGE argument that cannot be right whatever the server says.
type refUsage string

func (e refUsage) Error() string { return string(e) }

var (
	idRe       = regexp.MustCompile(`^[0-9]+$`)
	spaceKeyRe = regexp.MustCompile(`^~?[A-Za-z0-9][A-Za-z0-9_.-]*$`)
)

const pageFormsHelp = "a page id, a page URL on the configured site, or KEY:Title"

// parsePageRef classifies one PAGE argument. site is called only for a URL; it
// returns the configured origin (or the configuration error). Accepted:
//
//	100003                                          an id
//	https://SITE/wiki/spaces/KEY/pages/ID[/Title]   parsed, never fetched
//	https://SITE/wiki/pages/viewpage.action?pageId=ID
//	https://SITE/wiki/display/KEY/Title             KEY:Title
//	KEY:Title                                       split at the first colon
//
// Refused with refUsage: a URL on another host (nothing is ever requested from
// it), a tiny link (/wiki/x/...: resolving it takes a request to a URL the
// server decides), a URL of another kind and a bare title.
func parsePageRef(raw string, site func() (string, error)) (pageRef, error) {
	ref := strings.TrimSpace(raw)
	r := pageRef{raw: raw}
	switch {
	case idRe.MatchString(ref):
		r.id = ref
		return r, nil
	case hasPrefixFold(ref, "http://") || hasPrefixFold(ref, "https://"):
		return parsePageURL(r, ref, site)
	}
	if key, title, ok := strings.Cut(ref, ":"); ok && spaceKeyRe.MatchString(key) && strings.TrimSpace(title) != "" {
		r.space, r.title = key, strings.TrimSpace(title)
		return r, nil
	}
	return r, refUsage(fmt.Sprintf("%q is not a page: use %s (a bare title is ambiguous)", raw, pageFormsHelp))
}

func parsePageURL(r pageRef, ref string, site func() (string, error)) (pageRef, error) {
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return r, refUsage(fmt.Sprintf("%q is not a page URL: use %s", r.raw, pageFormsHelp))
	}
	origin, err := site()
	if err != nil {
		return r, err
	}
	if !config.SameServer(origin, ref) {
		return r, refUsage(fmt.Sprintf("%s is not on the configured site %s: nothing was requested from it; pass the page id", hostOf(u), hostOf(mustURL(origin))))
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 || segs[0] != "wiki" {
		return r, refUsage(fmt.Sprintf("%s is not a page URL: use %s", hideURL(u), pageFormsHelp))
	}
	switch {
	case segs[1] == "spaces" && len(segs) >= 5 && segs[3] == "pages" && idRe.MatchString(segs[4]):
		r.id = segs[4]
	case segs[1] == "spaces" && len(segs) >= 6 && segs[3] == "pages" && segs[4] == "edit-v2" && idRe.MatchString(segs[5]):
		r.id = segs[5]
	case segs[1] == "pages" && len(segs) == 3 && segs[2] == "viewpage.action" && idRe.MatchString(u.Query().Get("pageId")):
		r.id = u.Query().Get("pageId")
	case segs[1] == "display" && len(segs) == 4 && spaceKeyRe.MatchString(segs[2]):
		title, err := url.QueryUnescape(segs[3])
		if err != nil || strings.TrimSpace(title) == "" {
			return r, refUsage(fmt.Sprintf("%s has an unreadable title: pass the page id", hideURL(u)))
		}
		r.space, r.title = segs[2], strings.TrimSpace(title)
	case segs[1] == "x":
		return r, refUsage(fmt.Sprintf("%s is a tiny link: it can only be resolved by following it, which cfl never does; pass the page id", hideURL(u)))
	default:
		return r, refUsage(fmt.Sprintf("%s is not a page URL: use %s", hideURL(u), pageFormsHelp))
	}
	return r, nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }
func hostOf(u *url.URL) string  { return u.Scheme + "://" + u.Host }

// hideURL is a URL for a message: no query, fragment or user info.
func hideURL(u *url.URL) string {
	c := *u
	c.RawQuery, c.Fragment, c.User = "", "", nil
	return c.String()
}

// resolver turns parsed references into page ids, and space ids into keys. It
// caches both space lookups for the run.
type resolver struct {
	c       *ctx
	keyToID map[string]string // lower-case key -> id
	idToKey map[string]string
}

func newResolver(c *ctx) *resolver {
	return &resolver{c: c, keyToID: map[string]string{}, idToKey: map[string]string{}}
}

type spaceBrief struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

func (r *resolver) remember(s spaceBrief) {
	r.keyToID[strings.ToLower(s.Key)] = s.ID
	r.idToKey[s.ID] = s.Key
}

// spaceID looks a space key up once per run.
func (r *resolver) spaceID(key string) (string, error) {
	if id, ok := r.keyToID[strings.ToLower(key)]; ok {
		return id, nil
	}
	cl, err := r.c.api()
	if err != nil {
		return "", err
	}
	var env struct {
		Results []spaceBrief `json:"results"`
	}
	if err := cl.Do("GET", "/wiki/api/v2/spaces", url.Values{"keys": {key}}, nil, &env); err != nil {
		return "", err
	}
	for _, s := range env.Results {
		if strings.EqualFold(s.Key, key) {
			r.remember(s)
			return s.ID, nil
		}
	}
	return "", fmt.Errorf("space %s not found or not visible to this account", key)
}

// spaceKey looks a space id up once per run.
func (r *resolver) spaceKey(id string) (string, error) {
	if key, ok := r.idToKey[id]; ok {
		return key, nil
	}
	cl, err := r.c.api()
	if err != nil {
		return "", err
	}
	var s spaceBrief
	if err := cl.Do("GET", "/wiki/api/v2/spaces/"+url.PathEscape(id), nil, nil, &s); err != nil {
		return "", err
	}
	if s.Key == "" {
		return "", fmt.Errorf("space %s has no key in the response", id)
	}
	s.ID = id
	r.remember(s)
	return s.Key, nil
}

// resolve returns the page id of ref. An id costs no request; KEY:Title takes
// one for the space (cached) and one for the page. The title lookup is
// case-insensitive on the server: an exact-case match wins, a single match that
// differs only in case is used with a warning, several refuse.
func (r *resolver) resolve(ref pageRef) (string, error) {
	if ref.id != "" {
		return ref.id, nil
	}
	spaceID, err := r.spaceID(ref.space)
	if err != nil {
		return "", err
	}
	cl, err := r.c.api()
	if err != nil {
		return "", err
	}
	var env struct {
		Results []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"results"`
	}
	q := url.Values{"space-id": {spaceID}, "title": {ref.title}, "status": {"current"}}
	if err := cl.Do("GET", "/wiki/api/v2/pages", q, nil, &env); err != nil {
		return "", err
	}
	var exact, folded []string // ids; folded = differs in case only
	title := map[string]string{}
	for _, p := range env.Results {
		title[p.ID] = p.Title
		switch {
		case p.Title == ref.title:
			exact = append(exact, p.ID)
		case strings.EqualFold(p.Title, ref.title):
			folded = append(folded, p.ID)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		return "", ambiguous(ref, exact, title)
	case len(folded) == 1:
		fmt.Fprintf(r.c.err, "warning: matched %q for %q\n", title[folded[0]], ref.title)
		return folded[0], nil
	case len(folded) > 1:
		return "", ambiguous(ref, folded, title)
	}
	return "", fmt.Errorf("no page titled %q in space %s; try: cfl page find --space %s --title %s",
		ref.title, ref.space, ref.space, shellWord(ref.title))
}

func ambiguous(ref pageRef, ids []string, title map[string]string) error {
	var parts []string
	for _, id := range ids {
		parts = append(parts, id+" "+strconv.Quote(title[id]))
	}
	return fmt.Errorf("%s:%s matches %d pages: %s; pass the page id", ref.space, ref.title, len(ids), strings.Join(parts, ", "))
}

// shellWord quotes a word for the try: hint when it needs it.
func shellWord(s string) string {
	if strings.ContainsAny(s, " \t\"'$`\\!*?;&|<>()[]{}#~") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

// isNotFound reports whether err is a Confluence 404.
func isNotFound(err error) bool {
	var e *client.Error
	return errors.As(err, &e) && e.Status == 404
}

// parseParentRef is parsePageRef for --parent: a folder URL
// (https://SITE/wiki/spaces/KEY/folder/ID) is also accepted. Foreign hosts and
// the other refusals are those of parsePageRef; nothing is requested.
func parseParentRef(raw string, site func() (string, error)) (pageRef, error) {
	ref := strings.TrimSpace(raw)
	r, err := parsePageRef(raw, site)
	var ru refUsage
	if err == nil || !errors.As(err, &ru) || !(hasPrefixFold(ref, "http://") || hasPrefixFold(ref, "https://")) {
		return r, err
	}
	u, uerr := url.Parse(ref)
	origin, oerr := site()
	if uerr != nil || oerr != nil || !config.SameServer(origin, ref) {
		return r, err
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) >= 5 && segs[0] == "wiki" && segs[1] == "spaces" && segs[3] == "folder" && idRe.MatchString(segs[4]) {
		return pageRef{raw: raw, id: segs[4], folder: true}, nil
	}
	return r, err
}
