package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// ctGolden pins the full output of one run (see TestGoldenDefaultOutput for the
// default form) in testdata/golden/<name>.txt; regenerate with -update-golden.
func ctGolden(t *testing.T, name string, args ...string) ctResult {
	t.Helper()
	r := ctRunCLI(t, args...)
	got := "$ " + ctCLIName + " " + strings.Join(args, " ") + "\n# exit " + itoa(r.Code) + "\n# stdout\n" + r.Stdout + "# stderr\n" + r.Stderr
	file := ctGoldenDir + "/" + name + ".txt"
	if *ctUpdateGolden {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return r
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%s: no golden file (run: go test -run Golden -update-golden): %v", name, err)
	}
	if got != string(want) {
		t.Errorf("%s: output changed (an interface change: update the skill and the changelog, then -update-golden)\n--- want\n%s--- got\n%s", name, want, got)
	}
	return r
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestSpaceListGoldens(t *testing.T) {
	ctGolden(t, "space_list_json", "space", "list", "--json")
	ctGolden(t, "space_list_empty", "space", "list", "--type", "personal")
	ctGolden(t, "space_list_empty_json", "space", "list", "--type", "personal", "--json")
	ctGolden(t, "space_list_more", "space", "list", "--limit", "1")
	ctGolden(t, "space_list_type_global", "space", "list", "--type", "global")
}

func TestSpaceListRequests(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want []string
	}{
		"default: API page size, follows the cursor to the end": {nil, []string{
			"GET /wiki/api/v2/spaces?sort=key",
			"GET /wiki/api/v2/spaces?cursor=Y3Vyc29yLTE%3D&limit=23&sort=key"}}, // asks only for the 23 still missing
		"below page size":      {[]string{"--limit", "1"}, []string{"GET /wiki/api/v2/spaces?limit=1&sort=key"}},
		"equal to page size":   {[]string{"--limit", "25"}, []string{"GET /wiki/api/v2/spaces?sort=key", "GET /wiki/api/v2/spaces?cursor=Y3Vyc29yLTE%3D&limit=23&sort=key"}}, // asks only for the 23 still missing
		"above page size":      {[]string{"--limit", "40"}, []string{"GET /wiki/api/v2/spaces?limit=40&sort=key", "GET /wiki/api/v2/spaces?cursor=Y3Vyc29yLTE%3D&limit=38&sort=key"}},
		"all: 250 per request": {[]string{"--limit", "0"}, []string{"GET /wiki/api/v2/spaces?limit=250&sort=key", "GET /wiki/api/v2/spaces?cursor=Y3Vyc29yLTE%3D&limit=250&sort=key"}},
		"type":                 {[]string{"--type", "global"}, []string{"GET /wiki/api/v2/spaces?sort=key&type=global"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := ctRunCLI(t, append([]string{"space", "list"}, tc.args...)...)
			if r.Code != 0 || r.Writes != 0 || strings.Join(ctLastRequests, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("exit %d writes %d, requests:\n%s\nwant:\n%s\nstderr %q", r.Code, r.Writes, strings.Join(ctLastRequests, "\n"), strings.Join(tc.want, "\n"), r.Stderr)
			}
		})
	}
}

func TestSpaceListOutputShape(t *testing.T) {
	r := ctRunCLI(t, "space", "list")
	lines := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
	if len(lines) != 4 || lines[0] != "key\tid\tname\ttype\thomepage" || r.Stderr != "" {
		t.Fatalf("stdout %q stderr %q", r.Stdout, r.Stderr)
	}
	// the made-up last space comes from the second page
	if lines[3] != "ZZ\t100099\tLast Space\tglobal\t100098" {
		t.Errorf("last row %q", lines[3])
	}
	for _, l := range lines {
		if strings.Count(l, "\t") != 4 {
			t.Errorf("row %q does not have 5 columns", l)
		}
	}
}

func TestSpaceListUsageErrorsDoNoWork(t *testing.T) {
	for _, args := range [][]string{
		{"space", "list", "--type", "bogus"},
		{"space", "list", "--limit", "-1"},
		{"space", "list", "--limit", "abc"},
		{"space", "list", "extra"},
		{"space", "nope"},
	} {
		ctWantUsageError(t, ctRunCLI(t, args...), "bad input", args)
	}
}

func TestSpaceListAuthFailureNamesTheSourceNotTheToken(t *testing.T) {
	r := ctRunFull(t, ctOpts{}, "wrong-token-9876", "space", "list")
	want := "error: confluence: HTTP 403: login refused: the email or API token is wrong, or the account or token has no Confluence access (the site answers both the same way) (token from CONFLUENCE_TOKEN (no keychain login))\n"
	if r.Code != 1 || r.Stdout != "" || r.Stderr != want {
		t.Errorf("exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
	}
	if strings.Contains(r.all(), "wrong-token-9876") {
		t.Error("token printed")
	}
}

func TestMissingConfigurationIsAFailureWithoutRequests(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{}, "no Confluence URL configured"},
		{map[string]string{"CONFLUENCE_URL": "https://x.atlassian.net"}, "no credentials configured"},
		{map[string]string{"CONFLUENCE_URL": "https://x.atlassian.net", "CONFLUENCE_TOKEN": "t"}, "no Confluence email configured"},
		{map[string]string{"CONFLUENCE_URL": "http://x.example.com"}, "https"},
	} {
		for _, k := range []string{"CONFLUENCE_URL", "CONFLUENCE_EMAIL", "CONFLUENCE_TOKEN"} {
			t.Setenv(k, tc.env[k])
		}
		t.Setenv("CFL_CONFIG", t.TempDir()+"/none.json")
		var out, errb strings.Builder
		code := run([]string{"space", "list"}, &out, &errb)
		if code != 1 || out.String() != "" || !strings.Contains(errb.String(), tc.want) || strings.Count(errb.String(), "\n") != 1 {
			t.Errorf("%v: exit %d stdout %q stderr %q", tc.env, code, out.String(), errb.String())
		}
	}
}
