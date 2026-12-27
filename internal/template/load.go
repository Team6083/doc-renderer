// Package template loads document templates and validates the data callers
// send for them. It knows nothing about particular documents.
//
// Layout of the template root directory:
//
//	<template>/v<n>/template.json   display name and description
//	<template>/v<n>/main.typ        entry point, reads data.json
//	<template>/v<n>/schema.json     JSON Schema (2020-12) of the data
//	<template>/v<n>/sample.json     fictional data that matches the schema
//	<template>/v<n>/...             other files the template uses
package template

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// DataFile is the name under which a render's data is placed next to main.typ.
const DataFile = "data.json"

// MainFile is the entry point of a template version.
const MainFile = "main.typ"

const (
	metaFile   = "template.json"
	schemaFile = "schema.json"
	sampleFile = "sample.json"

	// maxDepth bounds directory nesting, which also ends symlink cycles.
	maxDepth = 8
)

var (
	nameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// At most six digits, as documented in api/openapi.yaml.
	versionRe = regexp.MustCompile(`^v([1-9][0-9]{0,5})$`)
)

// Characters tells which characters can be printed.
type Characters interface{ Has(r rune) bool }

// File is one file of a template version.
type File struct {
	Path string // slash-separated, relative to the version directory
	Data []byte
}

// Version is one version of a template, fully read into memory.
type Version struct {
	Template    string
	Number      int
	Name        string
	Description string
	// Schema is schema.json as written.
	Schema []byte
	// Files are all files of the version, including the ones above.
	Files []File

	schema *jsonschema.Schema
	chars  Characters
}

// Template groups the versions of one template, oldest first.
type Template struct {
	Name     string
	Versions []*Version
}

// Catalog holds every loaded template. It never changes after Load.
type Catalog struct {
	templates []Template
}

// Templates returns all templates sorted by name.
func (c *Catalog) Templates() []Template { return c.templates }

// Find returns a template version, or nil.
func (c *Catalog) Find(name string, version int) *Version {
	for _, t := range c.templates {
		if t.Name != name {
			continue
		}
		for _, v := range t.Versions {
			if v.Number == version {
				return v
			}
		}
	}
	return nil
}

// LoadError carries every problem found in the template directory.
type LoadError struct {
	Problems []string
}

func (e *LoadError) Error() string {
	return "invalid templates:\n  - " + strings.Join(e.Problems, "\n  - ")
}

// Load reads and checks every template under root. Everything is read into
// memory, so later changes on disk have no effect. All problems are returned
// together as a *LoadError.
//
// try, unless nil, is called for every version without other problems, with its
// sample data. It should render the version; an error is reported as a problem.
//
// Symlinks are followed and names starting with a dot are skipped, because a
// mounted Kubernetes ConfigMap consists of symlinks into a "..data" directory.
func Load(root string, chars Characters, try func(v *Version, sample any) error) (*Catalog, error) {
	c := &Catalog{}
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	names, err := subdirs(root)
	if err != nil {
		return nil, &LoadError{Problems: []string{err.Error()}}
	}
	for _, name := range names {
		if !nameRe.MatchString(name) {
			fail("%s: a template name may only have lowercase letters, digits and single hyphens", name)
			continue
		}
		versions, err := subdirs(filepath.Join(root, name))
		if err != nil {
			fail("%v", err)
			continue
		}
		t := Template{Name: name}
		for _, dir := range versions {
			m := versionRe.FindStringSubmatch(dir)
			if m == nil {
				fail("%s/%s: a version directory must be named v1, v2, ...", name, dir)
				continue
			}
			n, _ := strconv.Atoi(m[1])
			v, errs := loadVersion(filepath.Join(root, name, dir), chars, try)
			for _, e := range errs {
				fail("%s/%s: %s", name, dir, e)
			}
			v.Template, v.Number = name, n
			t.Versions = append(t.Versions, v)
		}
		if len(versions) == 0 {
			fail("%s: no version directory", name)
		}
		slices.SortFunc(t.Versions, func(a, b *Version) int { return a.Number - b.Number })
		c.templates = append(c.templates, t)
	}
	if len(names) == 0 {
		fail("%s: no templates found", root)
	}
	if len(problems) > 0 {
		return nil, &LoadError{Problems: problems}
	}
	return c, nil
}

// subdirs lists the directories in dir (symlinks followed), sorted by name.
func subdirs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		fi, err := os.Stat(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if fi.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func loadVersion(dir string, chars Characters, try func(*Version, any) error) (*Version, []string) {
	v := &Version{chars: chars}
	files, err := readTree(dir, "", 0)
	if err != nil {
		return v, []string{err.Error()}
	}
	v.Files = files
	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Path] = f.Data
	}

	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for _, name := range []string{metaFile, MainFile, schemaFile, sampleFile} {
		if _, ok := byName[name]; !ok {
			fail("%s is missing", name)
		}
	}
	if _, ok := byName[DataFile]; ok {
		fail("%s is reserved for the caller's data", DataFile)
	}

	if raw, ok := byName[metaFile]; ok {
		if err := v.readMeta(raw); err != nil {
			fail("%s: %v", metaFile, err)
		}
	}
	if raw, ok := byName[schemaFile]; ok {
		v.Schema = raw
		if v.schema, err = compileSchema(raw); err != nil {
			fail("%s: %v", schemaFile, err)
		}
	}
	var sample any
	if raw, ok := byName[sampleFile]; ok {
		sample, err = Decode(raw)
		if err != nil {
			fail("%s: %v", sampleFile, err)
		} else if v.schema != nil {
			for _, e := range v.Validate(sample) {
				fail("%s: %s: %s (%s)", sampleFile, e.Field, e.Message, e.Code)
			}
		}
	}
	if len(problems) == 0 && try != nil {
		if err := try(v, sample); err != nil {
			fail("rendering %s failed: %v", sampleFile, err)
		}
	}
	return v, problems
}

func (v *Version) readMeta(raw []byte) error {
	var meta struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&meta); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing content")
	}
	if meta.Name == "" || meta.Description == "" {
		return errors.New("name and description are required")
	}
	v.Name, v.Description = meta.Name, meta.Description
	return nil
}

func readTree(dir, rel string, depth int) ([]File, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("%s: directories are nested too deeply", rel)
	}
	entries, err := os.ReadDir(filepath.Join(dir, rel))
	if err != nil {
		return nil, err
	}
	var out []File
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := path.Join(rel, e.Name())
		full := filepath.Join(dir, p)
		fi, err := os.Stat(full)
		if err != nil {
			return nil, err
		}
		switch {
		case fi.IsDir():
			sub, err := readTree(dir, p, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		case fi.Mode()&fs.ModeType == 0:
			data, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			out = append(out, File{Path: p, Data: data})
		default:
			return nil, fmt.Errorf("%s: not a regular file", p)
		}
	}
	return out, nil
}

const schemaDialect = "https://json-schema.org/draft/2020-12/schema"

type noLoader struct{}

func (noLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("references to other documents are not allowed: %s", url)
}

func compileSchema(raw []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	root, ok := doc.(map[string]any)
	if !ok || root["$schema"] != schemaDialect {
		return nil, fmt.Errorf("$schema must be %q", schemaDialect)
	}
	if root["type"] != "object" {
		return nil, errors.New(`the top level must have "type": "object"`)
	}
	if err := checkClosed(root, "$"); err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.UseLoader(noLoader{})
	c.AssertFormat()
	const url = "template:///schema.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, err
	}
	return c.Compile(url)
}

// checkClosed requires "additionalProperties": false on every object schema,
// so a misspelled field is always reported instead of silently not printed.
func checkClosed(s map[string]any, at string) error {
	props, hasProps := s["properties"].(map[string]any)
	if (hasProps || s["type"] == "object") && s["additionalProperties"] != false {
		return fmt.Errorf(`%s: object schemas need "additionalProperties": false`, at)
	}
	check := func(sub any, at string) error {
		if m, ok := sub.(map[string]any); ok {
			return checkClosed(m, at)
		}
		return nil
	}
	for _, group := range []map[string]any{props, asMap(s["$defs"])} {
		for name, sub := range group {
			if err := check(sub, at+"."+name); err != nil {
				return err
			}
		}
	}
	if prefix, ok := s["prefixItems"].([]any); ok {
		for i, sub := range prefix {
			if err := check(sub, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return check(s["items"], at+"[]")
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
