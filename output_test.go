package main

import (
	"bytes"
	"testing"
)

func TestTSVFieldEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"plain":      "plain",
		"a\tb":       `a\tb`,
		"a\nb":       `a\nb`,
		"a\r\nb":     `a\r\nb`,
		`back\slash`: `back\\slash`,
		"":           "",
	} {
		if got := tsvField(in); got != want {
			t.Errorf("tsvField(%q) = %q, want %q", in, got, want)
		}
	}
	var b bytes.Buffer
	writeTSV(&b, []string{"a", "b"}, [][]string{{"x\ty", "z\nw"}, {"", "q"}})
	if got, want := b.String(), "a\tb\nx\\ty\tz\\nw\n\tq\n"; got != want {
		t.Errorf("writeTSV = %q, want %q", got, want)
	}
}

func TestWriteJSONDropsEmptyAndIsOneLine(t *testing.T) {
	type rec struct {
		ID    string         `json:"id"`
		Name  string         `json:"name"`
		Note  string         `json:"note"`
		Count int            `json:"count"`
		OK    bool           `json:"ok"`
		Tags  []string       `json:"tags"`
		Sub   map[string]any `json:"sub"`
	}
	var b bytes.Buffer
	if err := writeJSON(&b, []rec{{ID: "1", Name: "a<b>", Sub: map[string]any{"x": ""}}, {ID: "2", Tags: []string{"t"}}}); err != nil {
		t.Fatal(err)
	}
	want := `[{"count":0,"id":"1","name":"a<b>","ok":false},{"count":0,"id":"2","ok":false,"tags":["t"]}]` + "\n"
	if b.String() != want {
		t.Errorf("got  %q\nwant %q", b.String(), want)
	}
	// an empty list is [], an empty object {}
	b.Reset()
	writeJSON(&b, []rec{})
	writeJSON(&b, rec{})
	if b.String() != "[]\n{\"count\":0,\"ok\":false}\n" {
		t.Errorf("empty: %q", b.String())
	}
	b.Reset()
	writeJSON(&b, map[string]string{"a": ""})
	if b.String() != "{}\n" {
		t.Errorf("all-empty object: %q", b.String())
	}
}

func TestDate(t *testing.T) {
	for in, want := range map[string]string{
		"2026-01-02T03:04:05.000Z": "2026-01-02",
		"2026-01-02":               "2026-01-02",
		"2026-01-02 03:04":         "2026-01-02",
		"":                         "",
		"yesterday":                "yesterday",
		"2026-1-02T00:00":          "2026-1-02T00:00",
		"2026-01-02x":              "2026-01-02x",
	} {
		if got := date(in); got != want {
			t.Errorf("date(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		shown int
		more  bool
		limit int
		want  string
	}{
		"complete":        {3, false, 25, ""},
		"empty":           {0, false, 25, "no results\n"},
		"capped":          {2, true, 2, "more: --limit 0\n"},
		"all but cap hit": {200, true, 0, "more: stopped after 200 requests\n"},
		"empty but more":  {0, true, 25, "no results\nmore: --limit 0\n"},
	} {
		var b bytes.Buffer
		listStatus(&b, tc.shown, tc.more, tc.limit, 200)
		if b.String() != tc.want {
			t.Errorf("%s: %q, want %q", name, b.String(), tc.want)
		}
	}
}
