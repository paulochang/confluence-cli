package main // ADAPT: same package as adapter_test.go

// Skill-structure tests: SKILL.md is the only entry point, so every
// references/*.md file must be linked from it and every link must resolve,
// and its frontmatter description must be valid YAML.
// The drift tests read SKILL.md plus all references as one text. Needs
// drift_test.go (ctSkillFiles) and adapter_test.go.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestSkillReferencesLinked prevents SKILL.md linking a reference file that
// does not exist, and a reference file SKILL.md never links (the agent only
// finds a reference through SKILL.md).
func TestSkillReferencesLinked(t *testing.T) {
	linked := map[string]bool{}
	for _, m := range regexp.MustCompile(`references/[A-Za-z0-9_.-]+\.md`).FindAllString(ctReadFile(t, ctSkillDir+"/SKILL.md"), -1) {
		linked[m] = true
		if _, err := os.Stat(filepath.Join(ctSkillDir, m)); err != nil {
			t.Errorf("SKILL.md links %s, which does not exist", m)
		}
	}
	for _, f := range ctSkillFiles(t)[1:] {
		rel := "references/" + filepath.Base(f)
		if !linked[rel] {
			t.Errorf("%s exists but SKILL.md does not link it", rel)
		}
	}
}

// TestSkillDescriptionIsValidYAML prevents a frontmatter that strict YAML
// parsers (GitHub's file view, skill registries) reject. An unquoted
// description holding ": " or " #" fails with "mapping values are not allowed
// in this context", while agents and plugin validators read it loosely, so
// nothing else catches it. A one-line description is double-quoted, with no
// `"` or `\` inside (they would need escaping); a > or | block is fine too.
func TestSkillDescriptionIsValidYAML(t *testing.T) {
	m := regexp.MustCompile(`(?m)^description:[ \t]*(.*)$`).FindStringSubmatch(ctReadFile(t, ctSkillDir+"/SKILL.md"))
	if m == nil {
		t.Fatal("SKILL.md has no description: line in its frontmatter")
	}
	v := strings.TrimSpace(m[1])
	if strings.HasPrefix(v, ">") || strings.HasPrefix(v, "|") {
		return
	}
	if len(v) < 2 || v[0] != '"' || v[len(v)-1] != '"' {
		t.Fatalf("the description must be a double-quoted string or a > / | block, got %.40q...", v)
	}
	if strings.ContainsAny(v[1:len(v)-1], "\"\\") {
		t.Error("the description contains \" or \\, which would need YAML escaping")
	}
}
