package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/paulochang/confluence-cli/internal/convert"
)

func TestPageViewGoldens(t *testing.T) {
	// the contract golden (page_view) is the live doc in markdown
	ctGolden(t, "page_view_live_storage", "page", "view", "100009", "--format", "raw")
	ctGolden(t, "page_view_live_json", "page", "view", "100009", "--json")
	ctGolden(t, "page_view_storage_cut", "page", "view", "100003", "--format", "raw", "--max-bytes", "300")
	ctGolden(t, "page_view_multi", "page", "view", "100009", "100005", "--format", "raw", "--max-bytes", "150")
	ctGolden(t, "page_view_partial_failure", "page", "view", "100009", "100999", "EX:No Such Page", "100009", "--format", "raw")
	ctGolden(t, "page_view_json_multi", "page", "view", "100009", "100005", "--json", "--format", "raw", "--max-bytes", "120")
	ctGolden(t, "page_view_markdown", "page", "view", "100003")
	ctGolden(t, "page_view_stripped", "page", "view", "100007", "--format", "stripped", "--max-bytes", "600")
	ctGolden(t, "page_view_stripped_body_only", "page", "view", "100005", "--format", "stripped", "--body-only")
	ctGolden(t, "page_view_body_only", "page", "view", "100009", "--format", "raw", "--body-only")
}

func TestPageViewHeaderAndRequests(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100003", "--format", "raw", "--max-bytes", "0")
	if r.Code != 0 || r.Stderr != "" || r.Writes != 0 {
		t.Fatalf("exit %d stderr %q", r.Code, r.Stderr)
	}
	head, body, ok := strings.Cut(r.Stdout, "\n\n")
	want := "id: 100003\ntitle: Example Page 1\ntype: page\nspace: EX\nversion: 20\nupdated: 2025-02-28\nurl: https://example.atlassian.net/wiki/spaces/EX/pages/100003/Example+Page+1"
	if !ok || head != want {
		t.Errorf("header:\n%s\nwant:\n%s", head, want)
	}
	var page struct {
		Body struct{ Storage struct{ Value string } }
	}
	json.Unmarshal(ctFixture(t, "page-storage-1.json"), &page)
	if strings.TrimSuffix(body, "\n") != strings.TrimSuffix(page.Body.Storage.Value, "\n") {
		t.Errorf("storage body differs from the fixture (%d vs %d bytes)", len(body), len(page.Body.Storage.Value))
	}
	wantReqs := "GET /wiki/api/v2/pages/100003?body-format=storage|GET /wiki/api/v2/spaces/100002"
	if strings.Join(ctLastRequests, "|") != wantReqs {
		t.Errorf("requests %v", ctLastRequests)
	}
}

func TestPageViewTypeIsLiveOnlyForLiveDocs(t *testing.T) {
	if r := ctRunCLI(t, "page", "view", "100009", "--format", "raw"); !strings.Contains(r.Stdout, "\ntype: live\n") || !strings.Contains(r.Stdout, "\nspace: LV\n") {
		t.Errorf("live doc: %q", r.Stdout)
	}
	if r := ctRunCLI(t, "page", "view", "100005", "--format", "raw", "--max-bytes", "1"); !strings.Contains(r.Stdout, "\ntype: page\n") {
		t.Errorf("normal page: %q", r.Stdout)
	}
}

func TestPageViewMarkdownUsesTheConverterAndReportsItsWarnings(t *testing.T) {
	for _, id := range []string{"100003", "100005", "100007", "100009"} {
		var page struct {
			Body struct{ Storage struct{ Value string } }
		}
		name := ctPageFixtures[id]
		json.Unmarshal(ctFixture(t, name), &page)
		want, err := convert.StorageToMarkdown(page.Body.Storage.Value)
		if err != nil {
			t.Fatal(err)
		}
		r := ctRunCLI(t, "page", "view", id, "--max-bytes", "0")
		_, body, _ := strings.Cut(r.Stdout, "\n\n")
		if r.Code != 0 || strings.TrimSuffix(body, "\n") != strings.TrimSuffix(want.Markdown, "\n") {
			t.Errorf("%s: exit %d, body is not the converter's output", id, r.Code)
		}
		var wantErr []string
		if n := len(want.Unrendered); n > 0 {
			wantErr = append(wantErr, fmt.Sprintf("warning: page %s: %d macros not rendered: %s", id, n, strings.Join(want.Unrendered, ", ")))
		}
		for _, n := range want.Notes {
			wantErr = append(wantErr, "warning: page "+id+": "+oneLine(n))
		}
		if got := strings.TrimSuffix(r.Stderr, "\n"); got != strings.Join(wantErr, "\n") {
			t.Errorf("%s: stderr %q, want %q", id, got, strings.Join(wantErr, "\n"))
		}
	}
}

func TestPageViewJSON(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100003", "100009", "--json", "--format", "raw", "--max-bytes", "80")
	var recs []map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &recs); err != nil || len(recs) != 2 || strings.Count(r.Stdout, "\n") != 1 || strings.Contains(r.Stdout, "---") {
		t.Fatalf("stdout %q: %v", r.Stdout, err)
	}
	rec := recs[0]
	if rec["updated"] != "2025-02-28T08:33:28.000Z" || rec["version"] != float64(20) || rec["type"] != "page" || rec["space"] != "EX" ||
		rec["url"] != "https://example.atlassian.net/wiki/spaces/EX/pages/100003/Example+Page+1" || rec["id"] != "100003" {
		t.Errorf("record %v", rec)
	}
	if !regexp.MustCompile(`warning: page 100003: body cut at \d+ bytes`).MatchString(r.Stderr) || !strings.HasSuffix(r.Stderr, "more: --max-bytes 0\n") {
		t.Errorf("stderr %q", r.Stderr)
	}
}

func TestPageViewCutsAtALineAndSaysMore(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100003", "100005", "--format", "raw", "--max-bytes", "400")
	if strings.Count(r.Stderr, "more: --max-bytes 0\n") != 1 {
		t.Errorf("more: line must appear once: %q", r.Stderr)
	}
	for _, id := range []string{"100003", "100005"} {
		m := regexp.MustCompile(`warning: page ` + id + `: body cut at (\d+) bytes`).FindStringSubmatch(r.Stderr)
		if m == nil || m[1] > "400" && len(m[1]) >= 3 && m[1] != "400" && len(m[1]) > 3 {
			t.Errorf("%s: stderr %q", id, r.Stderr)
		}
	}
	r = ctRunCLI(t, "page", "view", "100009", "--format", "raw", "--max-bytes", "0")
	if strings.Contains(r.all(), "cut") || strings.Contains(r.all(), "more:") {
		t.Errorf("0 means no cut: %q", r.all())
	}
}

func TestPageViewStorageIsNotCutByDefault(t *testing.T) {
	want := ctBigStorage(t)
	if len(want) <= defaultMaxBytes {
		t.Fatalf("test body is %d bytes: it must exceed the markdown default %d", len(want), defaultMaxBytes)
	}
	r := ctRunFull(t, ctOpts{bigPage: true}, ctGoodToken, "page", "view", "100003", "--format", "raw")
	_, body, _ := strings.Cut(r.Stdout, "\n\n")
	if r.Code != 0 || strings.TrimSuffix(body, "\n") != strings.TrimSuffix(want, "\n") || r.Stderr != "" {
		t.Errorf("exit %d, body %d of %d bytes, stderr %q", r.Code, len(body), len(want), r.Stderr)
	}
	// an explicit --max-bytes still cuts storage, and says so
	r = ctRunFull(t, ctOpts{bigPage: true}, ctGoodToken, "page", "view", "100003", "--format", "raw", "--max-bytes", "1000")
	if !strings.Contains(r.Stderr, "warning: page 100003: body cut at ") || !strings.HasSuffix(r.Stderr, "more: --max-bytes 0\n") {
		t.Errorf("explicit cut: stderr %q", r.Stderr)
	}
	// markdown keeps its 32768 default (the cut applies to the converted text)
	r = ctRunFull(t, ctOpts{bigPage: true}, ctGoodToken, "page", "view", "100003")
	if strings.Contains(r.Stderr, "body cut") && len(r.Stdout) > defaultMaxBytes+600 {
		t.Errorf("markdown cap not applied: %d bytes", len(r.Stdout))
	}
	if h := ctRunCLI(t, "page", "view", "-h").Stdout; !strings.Contains(h, "markdown 32768, else 0 = no cut") {
		t.Errorf("help: %q", h)
	}
}

func TestPageViewJSONShapeFollowsJira(t *testing.T) {
	// one PAGE: an object; several: one compact array (also when one failed or one is left)
	one := ctRunCLI(t, "page", "view", "100009", "--json", "--format", "raw")
	var obj map[string]any
	if json.Unmarshal([]byte(one.Stdout), &obj) != nil || obj["id"] != "100009" || strings.Count(one.Stdout, "\n") != 1 {
		t.Errorf("one: %q", one.Stdout)
	}
	many := ctRunCLI(t, "page", "view", "100009", "100005", "--json", "--format", "raw", "--max-bytes", "50")
	var arr []map[string]any
	if json.Unmarshal([]byte(many.Stdout), &arr) != nil || len(arr) != 2 || arr[1]["id"] != "100005" || strings.Count(many.Stdout, "\n") != 1 {
		t.Errorf("many: %q", many.Stdout)
	}
	part := ctRunCLI(t, "page", "view", "100999", "100009", "--json", "--format", "raw")
	arr = nil
	if part.Code != 1 || json.Unmarshal([]byte(part.Stdout), &arr) != nil || len(arr) != 1 || arr[0]["id"] != "100009" {
		t.Errorf("partial: exit %d %q", part.Code, part.Stdout)
	}
	allFail := ctRunCLI(t, "page", "view", "100999", "100998", "--json")
	if allFail.Code != 1 || allFail.Stdout != "[]\n" {
		t.Errorf("all failed: %q", allFail.Stdout)
	}
	// one PAGE that fails prints no JSON at all
	if f := ctRunCLI(t, "page", "view", "100999", "--json"); f.Code != 1 || f.Stdout != "" {
		t.Errorf("single failure: %q", f.Stdout)
	}
}

func TestCutBody(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		max  int
		want string
		cut  bool
	}{
		"fits":                          {"a\nb\n", 10, "a\nb\n", false},
		"exact":                         {"a\nb\n", 4, "a\nb\n", false},
		"zero is all":                   {"a\nb\n", 0, "a\nb\n", false},
		"at a line":                     {"aaa\nbbb\nccc\n", 9, "aaa\nbbb\n", true},
		"mid line":                      {"aaa\nbbb\nccc\n", 6, "aaa\n", true},
		"one long line":                 {"abcdefghij", 4, "abcd", true},
		"rune boundary":                 {"aä", 2, "a", true}, // ä is two bytes
		"first line is longer than max": {"abcdefgh\nij", 3, "abc", true},
	} {
		got, n, cut := cutBody(tc.in, tc.max)
		if got != tc.want || cut != tc.cut || n != len(got) {
			t.Errorf("%s: %q %d %v, want %q %v", name, got, n, cut, tc.want, tc.cut)
		}
	}
}

func TestPageViewBatchFailureContinuesAndExits1(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100999", "100009", "EX:Nope", "--format", "raw")
	wantErr := "error: page 100999 not found or not visible to this account\n" +
		"error: EX:Nope: no page titled \"Nope\" in space EX; try: cfl page find --space EX --title Nope\n"
	if r.Code != 1 || r.Stderr != wantErr {
		t.Errorf("exit %d stderr %q", r.Code, r.Stderr)
	}
	if !strings.HasPrefix(r.Stdout, "id: 100009\n") || strings.Contains(r.Stdout, "---") {
		t.Errorf("a failed first page must not leave a separator: %q", r.Stdout)
	}
}

func TestPageViewSeparatorIsOneLineBetweenRecords(t *testing.T) {
	r := ctRunCLI(t, "page", "view", "100009", "100009", "100009", "--format", "raw")
	if strings.Count(r.Stdout, "\n---\n") != 2 || strings.Count(r.Stdout, "id: 100009\n") != 3 {
		t.Errorf("stdout %q", r.Stdout)
	}
}

func TestPageViewErrorsNameTheCredentialSource(t *testing.T) {
	r := ctRunFull(t, ctOpts{}, "wrong-token-9876", "page", "view", "100003")
	if r.Code != 1 || !strings.HasPrefix(r.Stderr, "error: page 100003: confluence: HTTP 403: ") ||
		!strings.Contains(r.Stderr, "(token from CONFLUENCE_TOKEN (no keychain login))") || strings.Contains(r.all(), "wrong-token-9876") {
		t.Errorf("exit %d stderr %q", r.Code, r.Stderr)
	}
}

func TestPageViewUsageErrorsDoNoWork(t *testing.T) {
	for _, args := range [][]string{
		{"page", "view"},
		{"page", "view", "100003", "--format", "pdf"},
		{"page", "view", "100003", "--max-bytes", "-1"},
		{"page", "view", "100003", "--max-bytes", "x"},
		{"page", "view", "Some Title"},
		{"page", "view", "100003", "Some Title"},
		{"page", "view", "https://evil.example/wiki/spaces/EX/pages/1"},
		{"page", "view", "{SITE}/wiki/x/AbCdE"},
		{"page", "nope"},
	} {
		ctWantUsageError(t, ctRunFull(t, ctOpts{}, ctGoodToken, args...), "bad input", args)
	}
}

func TestPageViewAcceptsURLAndKeyTitle(t *testing.T) {
	for _, in := range []string{"{SITE}/wiki/spaces/EX/pages/100003/Example+Page+1", "EX:Example Page 1", "{SITE}/wiki/display/EX/Example+Page+1"} {
		r := ctRunFull(t, ctOpts{}, ctGoodToken, "page", "view", in, "--format", "raw", "--max-bytes", "1")
		if r.Code != 0 || !strings.HasPrefix(r.Stdout, "id: 100003\n") {
			t.Errorf("%q: exit %d stdout %q stderr %q", in, r.Code, r.Stdout, r.Stderr)
		}
	}
}

func TestPageViewSharesTheSpaceLookup(t *testing.T) {
	ctRunCLI(t, "page", "view", "100003", "100005", "100007", "--format", "raw", "--max-bytes", "1")
	n := 0
	for _, r := range ctLastRequests {
		if strings.Contains(r, "/spaces/") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("space lookups: %d in %v", n, ctLastRequests)
	}
}
