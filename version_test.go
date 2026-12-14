package main // ADAPT: same package as adapter_test.go

// Version test: VERSION and the newest CHANGELOG.md entry agree. Offline, no
// git. The release script (release.sh) checks the rest against git. Needs
// adapter_test.go and drift_test.go (ctReadFile).

import (
	"regexp"
	"strings"
	"testing"
)

// TestVersionFileAndChangelog prevents a CLI or skill change shipping without
// a version bump, and a VERSION that disagrees with the changelog. The newest
// heading is `## X.Y.Z (YYYY-MM-DD)`, or `## X.Y.Z (unreleased)` while the
// release PR is open: release.sh refuses an undated heading.
func TestVersionFileAndChangelog(t *testing.T) {
	ver := strings.TrimSpace(ctReadFile(t, ctVersionPath))
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(ver) {
		t.Fatalf("VERSION = %q, want X.Y.Z such as 0.4.0", ver)
	}
	headingRe := regexp.MustCompile(`^## ([0-9]+\.[0-9]+\.[0-9]+) \(([0-9]{4}-[0-9]{2}-[0-9]{2}|unreleased)\)$`)
	for _, line := range strings.Split(ctReadFile(t, ctChangelogPath), "\n") {
		if !strings.HasPrefix(line, "## ") {
			continue
		}
		m := headingRe.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("first CHANGELOG.md heading is %q, want `## X.Y.Z (YYYY-MM-DD)`", line)
		}
		if m[1] != ver {
			t.Errorf("first CHANGELOG.md heading is for %s, VERSION is %s: bump one to match the other", m[1], ver)
		}
		return
	}
	t.Error("CHANGELOG.md has no `## ` heading")
}
