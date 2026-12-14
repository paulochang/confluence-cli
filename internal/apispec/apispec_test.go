package apispec

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
)

func small(t *testing.T) *Index {
	t.Helper()
	b, err := os.ReadFile("testdata/small.json")
	if err != nil {
		t.Fatal(err)
	}
	ix, err := Build([]Raw{{"small", b}}, "2026-01-02")
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func find(ix *Index, method, path string) *Op {
	for i := range ix.Ops {
		if ix.Ops[i].Method == method && ix.Ops[i].Path == path {
			return &ix.Ops[i]
		}
	}
	return nil
}

func TestBuildResolvesRefs(t *testing.T) {
	ix := small(t)
	if want := []Spec{{"small", "Small test API", "9.9.9", "2026-01-02"}}; !reflect.DeepEqual(ix.Specs, want) {
		t.Errorf("specs = %+v", ix.Specs)
	}
	if len(ix.Ops) != 8 {
		t.Fatalf("%d ops, want 8", len(ix.Ops))
	}
	// A shared path parameter is overridden by the operation's own; a
	// parameter $ref is resolved.
	get := find(ix, "GET", "/wiki/api/v2/thing/{thingId}")
	wantP := []Param{{"thingId", "path", true, "integer"}, {"expand", "query", false, "string"}}
	if !reflect.DeepEqual(get.Params, wantP) {
		t.Errorf("params = %+v, want %+v", get.Params, wantP)
	}
	// Shared parameters apply to operations that declare none.
	put := find(ix, "PUT", "/wiki/api/v2/thing/{thingId}")
	if len(put.Params) != 1 || put.Params[0].Type != "string" {
		t.Errorf("put params = %+v", put.Params)
	}
	// The body $ref is resolved one level: Owner stays a name.
	wantB := &Body{ContentType: "application/json", Schema: "ThingInput", Required: true, Props: []Prop{
		{"labels", "array of string", false}, {"name", "string", true}, {"owner", "Owner", false}}}
	if !reflect.DeepEqual(put.Body, wantB) {
		t.Errorf("body = %+v, want %+v", put.Body, wantB)
	}
	post := find(ix, "POST", "/wiki/api/v2/things")
	if post.Body.Schema != "array of ThingInput" || len(post.Body.Props) != 3 || post.Body.Required {
		t.Errorf("array body = %+v", post.Body)
	}
	if q := find(ix, "GET", "/wiki/api/v2/things").Params[0]; q.Type != "array of string" {
		t.Errorf("query type = %q", q.Type)
	}
	if !find(ix, "DELETE", "/wiki/api/v2/thing/{thingId}").Deprecated || get.Deprecated {
		t.Error("deprecated flags wrong")
	}
}

func TestBuildIsStable(t *testing.T) {
	first, err := Encode(small(t))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ { // map iteration order differs per run
		again, _ := Encode(small(t))
		if !bytes.Equal(first, again) {
			t.Fatal("two builds of the same spec differ")
		}
	}
	back, err := Decode(first)
	if err != nil || !reflect.DeepEqual(back, small(t)) {
		t.Errorf("round trip: %v", err)
	}
}

func TestLookup(t *testing.T) {
	ix := small(t)
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/wiki/api/v2/thing/{thingId}", "/wiki/api/v2/thing/{thingId}"},
		{"get", "/wiki/api/v2/thing/42", "/wiki/api/v2/thing/{thingId}"},
		{"GET", "/wiki/api/v2/thing/special", "/wiki/api/v2/thing/special"}, // literal beats template
		{"PUT", "/wiki/api/v2/thing/special", "/wiki/api/v2/thing/{thingId}"},
		{"GET", "/wiki/api/v2/thing/special/part/7", "/wiki/api/v2/thing/special/part/{partId}"},
		{"GET", "/wiki/api/v2/thing/other/part/7", "/wiki/api/v2/thing/{thingId}/part/{partId}"},
		{"GET", "/wiki/api/v2/things/", "/wiki/api/v2/things"},
	} {
		op, _ := ix.Lookup(c.method, c.path)
		if op == nil || op.Path != c.want {
			t.Errorf("Lookup(%s %s) = %v, want %s", c.method, c.path, op, c.want)
		}
	}
	if op, have := ix.Lookup("POST", "/wiki/api/v2/thing/1"); op != nil || !reflect.DeepEqual(have, []string{"DELETE", "GET", "PUT"}) {
		t.Errorf("wrong method: %v %v", op, have)
	}
	if op, have := ix.Lookup("GET", "/wiki/api/v2/nothing"); op != nil || have != nil {
		t.Errorf("unknown path: %v %v", op, have)
	}
	if op, _ := ix.Lookup("GET", "/wiki/api/v2/thing/1/part"); op != nil {
		t.Error("a shorter path must not match")
	}
}

func TestSearch(t *testing.T) {
	ix := small(t)
	paths := func(terms []string, method string) []string {
		var out []string
		for _, o := range ix.Search(terms, method) {
			out = append(out, o.Method+" "+o.Path)
		}
		return out
	}
	if got := paths([]string{"THING", "part"}, ""); len(got) != 2 {
		t.Errorf("AND, case-insensitive: %v", got)
	}
	if got := paths([]string{"parts"}, ""); len(got) != 2 { // a tag
		t.Errorf("tag match: %v", got)
	}
	if got := paths([]string{"getSpecial"}, ""); len(got) != 2 { // operationId, prefix of getSpecialPart
		t.Errorf("operationId match: %v", got)
	}
	if got := paths([]string{"thing", "nonsense"}, ""); len(got) != 0 {
		t.Errorf("a missing term must exclude: %v", got)
	}
	// Path hits first, deprecated last.
	got := paths([]string{"thing", "create"}, "")
	if len(got) != 1 || got[0] != "POST /wiki/api/v2/things" {
		t.Errorf("got %v", got)
	}
	all := paths([]string{"thing"}, "")
	if all[len(all)-1] != "DELETE /wiki/api/v2/thing/{thingId}" {
		t.Errorf("deprecated must be last: %v", all)
	}
	if got := paths([]string{"part"}, ""); got[0] != "GET /wiki/api/v2/thing/special/part/{partId}" {
		t.Errorf("order: %v", got)
	}
	if got := paths([]string{"thing"}, "post"); len(got) != 1 {
		t.Errorf("--method: %v", got)
	}
	// A path hit outranks a summary-only hit ("special" is in the summary
	// of getSpecialPart, and in two paths).
	r := ix.Search([]string{"things", "search"}, "")
	if len(r) != 1 || r[0].OperationID != "searchThings" {
		t.Errorf("%v", r)
	}
}

func TestBuildPrefixesBase(t *testing.T) {
	v1 := `{"openapi":"3.0.1","info":{"title":"v1","version":"1"},"servers":[{"url":"//your-domain.atlassian.net"}],
	  "paths":{"/wiki/rest/api/search":{"get":{"summary":"Search"}}}}`
	sw := `{"swagger":"2.0","info":{"title":"sw","version":"2"},"basePath":"/wiki/rest/","paths":{"/x/{id}":{"get":{"summary":"X"}}}}`
	v2 := `{"openapi":"3.0.3","info":{"title":"v2","version":"2"},"servers":[{"url":"https://{your-domain}/wiki/api/v2"}],
	  "paths":{"/pages/{id}":{"get":{"summary":"Page"}}}}`
	ix, err := Build([]Raw{{"v1", []byte(v1)}, {"sw", []byte(sw)}, {"v2", []byte(v2)}}, "2026-01-02")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/wiki/rest/api/search", "/wiki/rest/x/{id}", "/wiki/api/v2/pages/{id}"} {
		if find(ix, "GET", p) == nil {
			t.Errorf("missing GET %s in %+v", p, ix.Ops)
		}
	}
	if op, _ := ix.Lookup("get", "/wiki/api/v2/pages/123"); op == nil || op.Path != "/wiki/api/v2/pages/{id}" {
		t.Errorf("lookup = %v", op)
	}
}

func TestBodyShapes(t *testing.T) {
	spec := `{"openapi":"3.0.3","info":{"title":"b","version":"1"},"servers":[{"url":"https://h/wiki/api/v2"}],
	"paths":{
	 "/ref":{"post":{"requestBody":{"$ref":"#/components/requestBodies/Create"}}},
	 "/oneof":{"post":{"requestBody":{"required":true,"content":{"application/json":{"schema":{"oneOf":[{"$ref":"#/components/schemas/Arr"},{"$ref":"#/components/schemas/Lab"}]}}}}}},
	 "/allof":{"post":{"requestBody":{"content":{"application/json":{"schema":{"allOf":[{"$ref":"#/components/schemas/Lab"},{"type":"object","properties":{"extra":{"type":"string"}}}]}}}}}},
	 "/inline":{"post":{"requestBody":{"content":{"application/json":{"schema":{"type":"object","required":["a"],"properties":{"a":{"type":"integer"}}}}}}}},
	 "/arr":{"post":{"requestBody":{"content":{"application/json":{"schema":{"type":"array","items":{"$ref":"#/components/schemas/Lab"}}}}}}}
	},
	"components":{
	 "requestBodies":{"Create":{"required":true,"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Lab"}}}}},
	 "schemas":{
	  "Lab":{"type":"object","required":["name"],"properties":{"prefix":{"type":"string"},"name":{"type":"string"}}},
	  "Arr":{"type":"array","items":{"$ref":"#/components/schemas/Lab"}}}}}`
	ix, err := Build([]Raw{{"x", []byte(spec)}}, "2026-01-02")
	if err != nil {
		t.Fatal(err)
	}
	lab := []Prop{{"name", "string", true}, {"prefix", "string", false}}
	labOpt := []Prop{{"name", "string", false}, {"prefix", "string", false}}
	for _, c := range []struct {
		path   string
		schema string
		req    bool
		props  []Prop
	}{
		{"/ref", "Lab", true, lab},
		{"/oneof", "Arr | Lab", true, labOpt},
		{"/allof", "Lab + object", false, []Prop{{"extra", "string", false}, {"name", "string", true}, {"prefix", "string", false}}},
		{"/inline", "object", false, []Prop{{"a", "integer", true}}},
		{"/arr", "array of Lab", false, lab},
	} {
		op := find(ix, "POST", "/wiki/api/v2"+c.path)
		if op == nil || op.Body == nil {
			t.Errorf("%s: no body", c.path)
			continue
		}
		b := op.Body
		if b.ContentType != "application/json" || b.Schema != c.schema || b.Required != c.req || !reflect.DeepEqual(b.Props, c.props) {
			t.Errorf("%s: body = %+v, want schema %q required %v props %v", c.path, *b, c.schema, c.req, c.props)
		}
	}
}

func TestEmbeddedIndex(t *testing.T) {
	ix, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(ix.Ops) < 300 {
		t.Errorf("only %d operations", len(ix.Ops))
	}
	if len(ix.Specs) != 2 || ix.Specs[0].Name != "v2" || ix.Specs[1].Name != "v1" {
		t.Fatalf("specs = %+v", ix.Specs)
	}
	for _, s := range ix.Specs {
		if s.Version == "" || len(s.Date) != 10 {
			t.Errorf("spec %+v lacks version or date", s)
		}
	}
	for _, o := range ix.Ops {
		if !strings.HasPrefix(o.Path, "/wiki/") {
			t.Errorf("%s %s does not start /wiki/", o.Method, o.Path)
		}
	}
	for _, w := range []struct {
		method, path string
		spec         int
	}{
		{"GET", "/wiki/api/v2/pages/{id}", 0},
		{"GET", "/wiki/rest/api/search", 1},
		{"POST", "/wiki/rest/api/content/{id}/label", 1},
	} {
		o := find(ix, w.method, w.path)
		if o == nil || o.Spec != w.spec {
			t.Errorf("%s %s missing or in the wrong spec: %v", w.method, w.path, o)
		}
	}
	if op, _ := ix.Lookup("GET", "/wiki/api/v2/pages/123456"); op == nil || op.Path != "/wiki/api/v2/pages/{id}" {
		t.Errorf("concrete lookup = %v", op)
	}
	pages := find(ix, "POST", "/wiki/api/v2/pages")
	if pages == nil || pages.Body == nil {
		t.Fatalf("POST /wiki/api/v2/pages has no body: %+v", pages)
	}
	have := map[string]bool{}
	for _, p := range pages.Body.Props {
		have[p.Name] = true
	}
	for _, n := range []string{"spaceId", "title", "body"} {
		if !have[n] {
			t.Errorf("pages body lacks prop %s: %+v", n, pages.Body)
		}
	}
	label := find(ix, "POST", "/wiki/rest/api/content/{id}/label")
	if label == nil || label.Body == nil || label.Body.Schema == "" || len(label.Body.Props) == 0 {
		t.Errorf("label body = %+v", label)
	}
}
