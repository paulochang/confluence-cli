package main

import (
	"errors"
	"strings"
	"testing"
)

const testSite = "https://example.atlassian.net"

func siteFunc() (string, error) { return testSite, nil }

func TestParsePageRefAcceptedForms(t *testing.T) {
	for in, want := range map[string]pageRef{
		"100003":   {id: "100003"},
		" 100003 ": {id: "100003"},
		testSite + "/wiki/spaces/EX/pages/100003/Example+Page+1":            {id: "100003"},
		testSite + "/wiki/spaces/EX/pages/100003":                           {id: "100003"},
		testSite + "/wiki/spaces/EX/pages/100003/":                          {id: "100003"},
		testSite + "/wiki/spaces/EX/pages/100003/T?focusedCommentId=9#x":    {id: "100003"},
		testSite + "/wiki/spaces/EX/pages/edit-v2/100003":                   {id: "100003"},
		testSite + "/wiki/pages/viewpage.action?pageId=100003":              {id: "100003"},
		"HTTPS://EXAMPLE.atlassian.net/wiki/pages/viewpage.action?pageId=7": {id: "7"},
		testSite + "/wiki/display/EX/Example+Page+1":                        {space: "EX", title: "Example Page 1"},
		testSite + "/wiki/display/EX/Q%26A+%C3%A4":                          {space: "EX", title: "Q&A ä"},
		"EX:Example Page 1":       {space: "EX", title: "Example Page 1"},
		"~abc123:My Page: part 2": {space: "~abc123", title: "My Page: part 2"},
		"ex: padded ":             {space: "ex", title: "padded"},
	} {
		got, err := parsePageRef(in, siteFunc)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		got.raw = ""
		if got != want {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
}

func TestParsePageRefRefusals(t *testing.T) {
	for in, want := range map[string]string{
		"https://evil.example/wiki/spaces/EX/pages/100003":          "not on the configured site",
		"https://example.atlassian.net.evil.example/wiki/x/AB":      "not on the configured site",
		"http://example.atlassian.net/wiki/spaces/EX/pages/1":       "not on the configured site", // other scheme
		"https://example.atlassian.net:8443/wiki/spaces/EX/pages/1": "not on the configured site",
		testSite + "/wiki/x/AbCdE":                                  "tiny link",
		testSite + "/wiki/x/AbCdE?secret=1":                         "tiny link",
		testSite + "/wiki/spaces/EX/overview":                       "not a page URL",
		testSite + "/browse/ABC-1":                                  "not a page URL",
		testSite + "/wiki/spaces/EX/pages/abc":                      "not a page URL",
		"Example Page 1":                                            "bare title",
		"Example":                                                   "bare title",
		"":                                                          "bare title",
		"EX:":                                                       "bare title",
		":title":                                                    "bare title",
		"my space:title":                                            "bare title",
	} {
		_, err := parsePageRef(in, siteFunc)
		var ru refUsage
		if !errors.As(err, &ru) {
			t.Errorf("%q: err = %v, want a usage refusal", in, err)
			continue
		}
		if want == "bare title" {
			if !strings.Contains(err.Error(), "a page id") || !strings.Contains(err.Error(), "KEY:Title") || !strings.Contains(err.Error(), "page URL") {
				t.Errorf("%q: message does not name the three forms: %v", in, err)
			}
		} else if !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want it to contain %q", in, err, want)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: query leaked into %v", in, err)
		}
	}
	// a tiny link says what to do
	_, err := parsePageRef(testSite+"/wiki/x/AbCdE", siteFunc)
	if err == nil || !strings.Contains(err.Error(), "pass the page id") {
		t.Errorf("tiny link: %v", err)
	}
}

func TestParsePageRefNeedsNoSiteForIdsAndTitles(t *testing.T) {
	boom := func() (string, error) { return "", errors.New("no configuration") }
	for _, in := range []string{"100003", "EX:Title"} {
		if _, err := parsePageRef(in, boom); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
	if _, err := parsePageRef(testSite+"/wiki/spaces/EX/pages/1", boom); err == nil || errors.As(err, new(refUsage)) {
		t.Errorf("a URL without configuration: %v", err)
	}
}

// resolveVia runs the resolver for refs against a fresh fake and returns ids,
// stderr, the requests made and the first error.
func resolveVia(t *testing.T, refs ...string) (ids []string, stderr string, reqs []string, err error) {
	t.Helper()
	f := ctSetupFake(t, ctOpts{}, ctGoodToken)
	var errb strings.Builder
	c := &ctx{out: &strings.Builder{}, err: &errb}
	res := newResolver(c)
	for _, in := range refs {
		in = strings.ReplaceAll(in, "{SITE}", f.srv.URL)
		ref, perr := parsePageRef(in, func() (string, error) {
			cl, err := c.api()
			if err != nil {
				return "", err
			}
			return cl.Site(), nil
		})
		if perr != nil {
			return ids, errb.String(), nil, perr
		}
		id, rerr := res.resolve(ref)
		if rerr != nil {
			err = rerr
			break
		}
		ids = append(ids, id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return ids, errb.String(), append([]string(nil), f.reqs...), err
}

func TestResolveIdsAndPageURLsMakeNoRequest(t *testing.T) {
	ids, _, reqs, err := resolveVia(t, "100003", "{SITE}/wiki/spaces/EX/pages/100005/Example+Page+2", "{SITE}/wiki/pages/viewpage.action?pageId=100007")
	if err != nil || strings.Join(ids, ",") != "100003,100005,100007" || len(reqs) != 0 {
		t.Errorf("ids %v requests %v err %v", ids, reqs, err)
	}
}

func TestResolveKeyTitleAndDisplayURL(t *testing.T) {
	for _, in := range []string{"EX:Example Page 1", "{SITE}/wiki/display/EX/Example+Page+1"} {
		ids, stderr, reqs, err := resolveVia(t, in)
		want := []string{"GET /wiki/api/v2/spaces?keys=EX", "GET /wiki/api/v2/pages?space-id=100002&status=current&title=Example+Page+1"}
		if err != nil || len(ids) != 1 || ids[0] != "100003" || stderr != "" || strings.Join(reqs, "|") != strings.Join(want, "|") {
			t.Errorf("%q: ids %v stderr %q requests %v err %v", in, ids, stderr, reqs, err)
		}
	}
}

func TestResolveCachesTheSpaceLookup(t *testing.T) {
	_, _, reqs, err := resolveVia(t, "EX:Example Page 1", "EX:Example Page 1", "ex:Example Page 1")
	spaceCalls := 0
	for _, r := range reqs {
		if strings.Contains(r, "/spaces") {
			spaceCalls++
		}
	}
	if err != nil || spaceCalls != 1 || len(reqs) != 4 {
		t.Errorf("space lookups %d, requests %v, err %v", spaceCalls, reqs, err)
	}
}

func TestResolveCaseMismatchUsesTheMatchWithAWarning(t *testing.T) {
	ids, stderr, _, err := resolveVia(t, "EX:example PAGE 1")
	if err != nil || ids[0] != "100003" || stderr != "warning: matched \"Example Page 1\" for \"example PAGE 1\"\n" {
		t.Errorf("ids %v stderr %q err %v", ids, stderr, err)
	}
}

func TestResolveAmbiguousCaseInsensitiveMatchRefuses(t *testing.T) {
	_, stderr, _, err := resolveVia(t, "EX:twin")
	if err == nil || stderr != "" || !strings.Contains(err.Error(), `100021 "Twin"`) || !strings.Contains(err.Error(), `100022 "TWIN"`) || !strings.Contains(err.Error(), "pass the page id") {
		t.Errorf("err = %v stderr %q", err, stderr)
	}
}

func TestResolveExactCaseWinsOverCaseVariants(t *testing.T) {
	// the made-up pair: asking for exactly "TWIN" picks that one, without a warning
	ids, stderr, _, err := resolveVia(t, "EX:TWIN")
	if err != nil || len(ids) != 1 || ids[0] != "100022" || stderr != "" {
		t.Errorf("ids %v stderr %q err %v", ids, stderr, err)
	}
}

func TestResolveNoMatchSuggestsFind(t *testing.T) {
	_, _, _, err := resolveVia(t, "EX:No Such Page")
	want := `no page titled "No Such Page" in space EX; try: cfl page find --space EX --title 'No Such Page'`
	if err == nil || err.Error() != want {
		t.Errorf("err = %v", err)
	}
	_, _, _, err = resolveVia(t, "NOPE:Title")
	if err == nil || err.Error() != "space NOPE not found or not visible to this account" {
		t.Errorf("unknown space: %v", err)
	}
	_, _, _, err = resolveVia(t, "EX:Plain")
	if err == nil || !strings.HasSuffix(err.Error(), "--title Plain") {
		t.Errorf("unquoted title: %v", err)
	}
}

func TestResolveSpaceKeyOfAPage(t *testing.T) {
	f := ctSetupFake(t, ctOpts{}, ctGoodToken)
	res := newResolver(&ctx{out: &strings.Builder{}, err: &strings.Builder{}})
	for i := 0; i < 2; i++ {
		if key, err := res.spaceKey("100002"); err != nil || key != "EX" {
			t.Fatalf("%q %v", key, err)
		}
	}
	if f.work.Load() != 1 {
		t.Errorf("space id lookups were not cached: %d requests", f.work.Load())
	}
	if _, err := res.spaceKey("999"); err == nil {
		t.Error("unknown space id accepted")
	}
}

func TestPageViewRefusalsSendNothing(t *testing.T) {
	for _, in := range []string{
		"{SITE}/wiki/x/AbCdE",
		"https://evil.example/wiki/spaces/EX/pages/100003",
		"Example Page 1",
	} {
		args := []string{"page", "view", "100003", in} // a good page first: still no request
		ctWantUsageError(t, ctRunFull(t, ctOpts{}, ctGoodToken, args...), "refused PAGE", args)
	}
}
