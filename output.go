package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// tsvField escapes one field so a record stays on one line and a tab stays a
// column separator: backslash, tab, newline and carriage return become \\, \t,
// \n and \r.
func tsvField(s string) string {
	if !strings.ContainsAny(s, "\\\t\n\r") {
		return s
	}
	return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`).Replace(s)
}

// writeTSV prints one header row and the rows, tab-separated, with every
// field escaped.
func writeTSV(w io.Writer, header []string, rows [][]string) {
	line := func(cells []string) {
		esc := make([]string, len(cells))
		for i, c := range cells {
			esc[i] = tsvField(c)
		}
		fmt.Fprintln(w, strings.Join(esc, "\t"))
	}
	line(header)
	for _, r := range rows {
		line(r)
	}
}

// dropEmpty removes null, "", empty arrays and empty objects from decoded
// JSON, recursively. It reports whether v itself is empty.
func dropEmpty(v any) (any, bool) {
	switch t := v.(type) {
	case nil:
		return nil, true
	case string:
		return t, t == ""
	case map[string]any:
		for k, x := range t {
			if y, empty := dropEmpty(x); empty {
				delete(t, k)
			} else {
				t[k] = y
			}
		}
		return t, len(t) == 0
	case []any:
		for i, x := range t {
			t[i], _ = dropEmpty(x) // list slots stay: positions carry meaning
		}
		return t, len(t) == 0
	}
	return v, false
}

// writeJSON prints v as one compact line with empty fields dropped (false and
// 0 are kept: they carry meaning). An empty top-level list prints as [], never
// null or {}, so consumers can always iterate.
func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var generic any
	if err := json.Unmarshal(b, &generic); err != nil {
		return err
	}
	_, isList := generic.([]any)
	generic, empty := dropEmpty(generic)
	if empty {
		generic = map[string]any{}
		if isList {
			generic = []any{}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf) // Encode ends the line
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil {
		return err
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// listStatus prints the stderr status of a list: `no results` when it is
// empty, and `more: --limit 0` when the server has more than was shown. When
// --limit 0 was already given, more means the request cap stopped the list.
func listStatus(w io.Writer, shown int, more bool, limit, requestCap int) {
	if shown == 0 {
		fmt.Fprintln(w, "no results")
	}
	switch {
	case more && limit == 0:
		fmt.Fprintf(w, "more: stopped after %d requests\n", requestCap)
	case more:
		fmt.Fprintln(w, "more: --limit 0")
	}
}

// listStatusTotal is listStatus for a server that counts its matches: a capped
// list says how many there are, `more: N total; --limit 0`. Without a count (or
// with --limit 0, where the request cap stopped the list) it is listStatus.
func listStatusTotal(w io.Writer, shown int, more bool, total, limit, requestCap int) {
	if !more || limit == 0 || total <= shown {
		listStatus(w, shown, more, limit, requestCap)
		return
	}
	fmt.Fprintf(w, "more: %d total; --limit 0\n", total)
}

// date trims an instant (2026-01-02T03:04:05.000Z) to YYYY-MM-DD for plain
// output; JSON keeps the full instant. Anything that does not start with a
// date is returned unchanged.
func date(instant string) string {
	if len(instant) >= 10 && instant[4] == '-' && instant[7] == '-' &&
		strings.Trim(instant[:4]+instant[5:7]+instant[8:10], "0123456789") == "" &&
		(len(instant) == 10 || instant[10] == 'T' || instant[10] == ' ') {
		return instant[:10]
	}
	return instant
}
