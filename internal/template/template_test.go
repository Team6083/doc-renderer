package template_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/team6083/doc-renderer/internal/template"
	"github.com/team6083/doc-renderer/internal/testutil"
)

type allChars struct{}

func (allChars) Has(rune) bool { return true }

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const minimalSchema = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"required":["a"],"properties":{"a":{"type":"string"}}}`

func version(prefix string) map[string]string {
	return map[string]string{
		prefix + "/template.json": `{"name":"N","description":"D"}`,
		prefix + "/main.typ":      "x",
		prefix + "/schema.json":   minimalSchema,
		prefix + "/sample.json":   `{"a":"b"}`,
	}
}

func TestLoadExamples(t *testing.T) {
	c := testutil.Examples(t)
	var names []string
	for _, x := range c.Templates() {
		names = append(names, x.Name)
	}
	if !slices.Equal(names, []string{"borrow-request", "receipt"}) {
		t.Fatalf("templates = %v", names)
	}
	if v := c.Find("receipt", 1); v == nil || v.Name != "收據" || len(v.Schema) == 0 {
		t.Fatalf("receipt/v1 = %+v", v)
	}
	if c.Find("receipt", 2) != nil || c.Find("nope", 1) != nil {
		t.Fatal("found a template that does not exist")
	}
}

func TestVersionsAreSortedNumerically(t *testing.T) {
	root := t.TempDir()
	for _, n := range []int{10, 2, 1} {
		write(t, root, version(fmt.Sprintf("x/v%d", n)))
	}
	c, err := template.Load(root, allChars{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, v := range c.Templates()[0].Versions {
		got = append(got, v.Number)
	}
	if !slices.Equal(got, []int{1, 2, 10}) {
		t.Fatalf("versions = %v", got)
	}
}

// A ConfigMap volume holds the files in a timestamped directory, a "..data"
// symlink to it, and one symlink per top-level entry.
func TestLoadConfigMapLayout(t *testing.T) {
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	// Mounted at the root, with items paths such as receipt/v1/main.typ.
	write(t, root, version("..2026_01_01/receipt/v1"))
	write(t, root, map[string]string{"..2026_01_01/receipt/v1/assets/logo.txt": "logo"})
	link("..2026_01_01", filepath.Join(root, "..data"))
	link("..data/receipt", filepath.Join(root, "receipt"))
	// Mounted at a version directory.
	write(t, root, version("form/v1/..2026_01_01"))
	link("..2026_01_01", filepath.Join(root, "form/v1/..data"))
	for _, f := range []string{"template.json", "main.typ", "schema.json", "sample.json"} {
		link("..data/"+f, filepath.Join(root, "form/v1", f))
	}

	c, err := template.Load(root, allChars{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	paths := func(name string) []string {
		var out []string
		for _, f := range c.Find(name, 1).Files {
			out = append(out, f.Path)
		}
		return out
	}
	if got := paths("receipt"); !slices.Contains(got, "assets/logo.txt") || len(got) != 5 {
		t.Errorf("receipt files = %v", got)
	}
	if got := paths("form"); len(got) != 4 {
		t.Errorf("form files = %v", got)
	}
}

func TestLoadReportsAllProblems(t *testing.T) {
	root := t.TempDir()
	a, b, c := version("a/v1"), version("b/v1"), version("c/v1")
	delete(a, "a/v1/main.typ")
	a["a/v1/data.json"] = "{}"
	a["a/v1/template.json"] = `{"name":"N"}`
	b["b/v1/schema.json"] = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"a":{"type":"strin"}}}`
	c["c/v1/sample.json"] = `{"a":1,"zz":2}`
	for _, m := range []map[string]string{a, b, c, {"Bad_Name/v1/x": "", "d/latest/x": "", "e/README": ""}} {
		write(t, root, m)
	}
	_, err := template.Load(root, allChars{}, nil)
	var le *template.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{
		"a/v1: main.typ is missing", "a/v1: data.json is reserved", "a/v1: template.json: name and description",
		"b/v1: schema.json:", "c/v1: sample.json: a:", "c/v1: sample.json: zz: Unknown field.",
		"Bad_Name:", "d/latest:", "e: no version directory",
	} {
		if !slices.ContainsFunc(le.Problems, func(p string) bool { return strings.HasPrefix(p, want) }) {
			t.Errorf("no problem starts with %q in:\n%v", want, err)
		}
	}
}

func TestLoadRejectsEmptyOrMissingDirectory(t *testing.T) {
	for _, dir := range []string{t.TempDir(), "/does/not/exist"} {
		if _, err := template.Load(dir, allChars{}, nil); err == nil {
			t.Errorf("Load(%s) succeeded", dir)
		}
	}
}

func TestLoadEndsSymlinkCycles(t *testing.T) {
	root := t.TempDir()
	write(t, root, version("x/v1"))
	if err := os.Symlink("..", filepath.Join(root, "x/v1/loop")); err != nil {
		t.Fatal(err)
	}
	if _, err := template.Load(root, allChars{}, nil); err == nil {
		t.Fatal("a symlink cycle was accepted")
	}
}

func TestSchemaRules(t *testing.T) {
	const head = `{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object",`
	for name, schema := range map[string]string{
		"no dialect":       `{"type":"object","additionalProperties":false}`,
		"open":             head + `"properties":{}}`,
		"open nested":      head + `"additionalProperties":false,"properties":{"a":{"type":"array","items":{"type":"object","properties":{"b":{}}}}}}`,
		"open definition":  head + `"additionalProperties":false,"$defs":{"d":{"type":"object"}}}`,
		"remote reference": head + `"additionalProperties":false,"properties":{"a":{"$ref":"https://example.com/x.json"}}}`,
		"file reference":   head + `"additionalProperties":false,"properties":{"a":{"$ref":"file:///etc/passwd"}}}`,
		"not JSON":         `{`,
	} {
		root := t.TempDir()
		files := version("x/v1")
		files["x/v1/schema.json"] = schema
		write(t, root, files)
		if _, err := template.Load(root, allChars{}, nil); err == nil || !strings.Contains(err.Error(), "schema.json") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func validate(t *testing.T, name string, change func(m map[string]any)) []string {
	t.Helper()
	v := testutil.Examples(t).Find(name, 1)
	raw, err := os.ReadFile(filepath.Join(testutil.ExampleTemplates(), name, "v1", "sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	change(m)
	if raw, err = json.Marshal(m); err != nil {
		t.Fatal(err)
	}
	data, err := template.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range v.Validate(data) {
		if e.Message == "" {
			t.Errorf("%s has no message", e.Field)
		}
		out = append(out, e.Field+" "+e.Code)
	}
	return out
}

func TestValidateListsAllProblems(t *testing.T) {
	got := validate(t, "receipt", func(m map[string]any) {
		delete(m, "payerName")
		m["number"] = "lower case"
		m["className"] = " 測試班"
		m["itemName"] = strings.Repeat("長", 101)
		m["amount"] = 2500
		m["year"] = 12
		m["extra"] = true
	})
	want := []string{
		"amount invalid", "className surrounding_whitespace", "extra unknown_field", "itemName too_long",
		"number invalid", "payerName required", "year out_of_range",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestValidateNestedPaths(t *testing.T) {
	got := validate(t, "borrow-request", func(m map[string]any) {
		m["issueDate"] = "2026-02-30"
		items := make([]any, 12)
		for i := range items {
			items[i] = map[string]any{"name": "x", "quantity": 1}
		}
		items[2] = map[string]any{"quantity": 0}
		items[10] = map[string]any{"name": "", "quantity": 1.5, "colour": "red"}
		m["items"] = items
	})
	want := []string{
		"issueDate invalid", "items[2].name required", "items[2].quantity out_of_range",
		"items[10].colour unknown_field", "items[10].name too_short", "items[10].quantity invalid",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if got := validate(t, "borrow-request", func(m map[string]any) { m["items"] = []any{} }); !slices.Equal(got, []string{"items too_short"}) {
		t.Errorf("empty items: %q", got)
	}
}

func TestValidateCharacters(t *testing.T) {
	got := validate(t, "borrow-request", func(m map[string]any) {
		m["contactName"] = "王堃喆𠮷" // rare, but in the font
		m["note"] = "第一行\r\n\t第二行"
		m["packaging"] = "箱\u0007"
		m["items"] = []any{map[string]any{"name": "馬達😀", "quantity": 1}}
	})
	if want := []string{"items[0].name unsupported_character", "packaging invalid"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	v := testutil.Examples(t).Find("receipt", 1)
	data, err := template.Decode([]byte(`{"number":"TEST-0001","className":"a","payerName":"b","itemName":"\ud800😀😀","amount":"1","year":2026}`))
	if err != nil {
		t.Fatal(err)
	}
	errs := v.Validate(data)
	if len(errs) != 1 || !strings.Contains(errs[0].Message, `"😀" (U+1F600)`) || !strings.Contains(errs[0].Message, "U+FFFD") ||
		strings.Count(errs[0].Message, "1F600") != 1 {
		t.Fatalf("%+v", errs)
	}
}

func TestValidateNonObjectAndExtremeNumbers(t *testing.T) {
	v := testutil.Examples(t).Find("receipt", 1)
	for body, want := range map[string]string{
		`[]`:   "$ invalid",
		`null`: "$ invalid",
		`{"number":"TEST-0001","className":"a","payerName":"b","itemName":"c","amount":"1","year":1e999999999}`:                       "year out_of_range",
		`{"number":"TEST-0001","className":"a","payerName":"b","itemName":"c","amount":"1","year":` + strings.Repeat("9", 5000) + `}`: "year out_of_range",
	} {
		data, err := template.Decode([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		errs := v.Validate(data)
		if len(errs) != 1 || errs[0].Field+" "+errs[0].Code != want {
			t.Errorf("%.60s: %+v, want %s", body, errs, want)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, bad := range []string{"", "{", "{} {}", "{}x", "\"\xff\"", "nul"} {
		if _, err := template.Decode([]byte(bad)); !errors.Is(err, template.ErrNotJSON) {
			t.Errorf("Decode(%q) = %v", bad, err)
		}
	}
}

func TestEncodeWritesWhatWasValidated(t *testing.T) {
	data, err := template.Decode([]byte(`{"a":"first","a":"last","n":[2026.0,2.026e3,1.50,12345678901234567890]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := template.Encode(data)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":"last","n":[2026,2026,1.50,12345678901234567890]}`; string(raw) != want {
		t.Fatalf("got %s, want %s", raw, want)
	}
}
