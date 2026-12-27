# Writing templates

A document type is a directory; the service needs no change for a new one.
[`examples/templates`](../examples/templates) has two complete examples.

```
<TEMPLATES_DIR>/<template>/v<n>/
  template.json   {"name": "...", "description": "..."}, shown in the template list
  main.typ        entry point; reads the data with json("data.json")
  schema.json     JSON Schema (draft 2020-12) of the data
  sample.json     fictional data that matches the schema
  *.typ           files that main.typ imports, optional
  assets/         logos and other files, optional
```

Template names use lowercase letters, digits and single hyphens. Names starting with a dot
are ignored and symlinks are followed, so a mounted Kubernetes ConfigMap works. All
templates are read and checked at startup, and each version is rendered once with its
sample, the same way as a request. A missing file, an invalid schema, a sample that does
not match, or a template that does not compile stops the service, with all problems listed
at once.

ConfigMap keys cannot contain a slash: map files in `assets/` with `items[].path` of the
volume, and use one ConfigMap per template version.

## Rules

* **Never change a published version.** Add `v<n+1>` instead; callers choose the version.
* **Everything that varies comes from the data.** Do not use `datetime.today()`, and set
  `#set document(date: none)`, so printing the same data again gives the same file.
* **Never pass data to `eval`.** Data printed as a string is not interpreted.
* **Text settings:** `#set text(font: "Noto Sans CJK TC", fallback: false, lang: "zh",
  region: "TW")`. Regular and Bold are available; do not fake other weights.
* **Only fonts and packages of the image exist.** Those are listed in
  `scripts/fetch-assets.sh`; the only package is `@preview/tiaoma:0.4.0` (barcodes).
* **Text written in the template itself** is not checked for missing glyphs; look at the
  result.
* **A version is self-contained.** The examples share their header, footer, field
  table and signature lines in `frame.typ`, with a copy in every version directory. Change
  the copy of a new version only.
* **Print the version** in a corner, so that a printout tells which template made it.

## Schema

* The top level is an object, and every object schema has `"additionalProperties": false`,
  so misspelled fields are reported.
* `$ref` works only within the file. `format` is enforced.
* Set `maxLength` and `maxItems` so that the longest input still fits the layout.
* For single-line text use the `line` definition of the examples. Its pattern rejects line
  breaks, tabs and surrounding whitespace; the last is reported as
  `surrounding_whitespace`.
* Send amounts as decimal strings.

The service itself rejects control characters except line breaks and tabs, and characters
the fonts cannot print (`unsupported_character`).

## Layout pitfalls

* Give `barcode` a `width`, a `height` and `fit: "stretch"`. With only a width the height
  grows as the number gets shorter. Leave blank space of ten times the narrowest bar on
  both sides; shorter numbers have wider bars, so set a minimum length in the schema.
* Typst prints nothing for a tab. Replace tabs with spaces in multi-line fields.
* A long word or a row of punctuation does not wrap and leaves its column. The `wrap`
  function in the examples adds break opportunities where they are needed.
* Use `block(sticky: true, ...)` for headings and for the text before signature lines, so
  that a page break does not separate them from what follows.

## Trying it out

```sh
dir=examples/templates/receipt/v1
cp $dir/sample.json $dir/data.json
.assets/bin/typst compile --font-path .assets/fonts --ignore-system-fonts \
  --package-path .assets/packages $dir/main.typ receipt.pdf
rm $dir/data.json   # reserved name: the service refuses to start with it
```

Check the longest allowed input as well as the sample, page by page.
