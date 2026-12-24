# Contributing

Thanks for helping out. Please open an issue before starting large changes.

## Setup

* Go (the version in `go.mod`), on Linux x86-64.
* `curl`, `xz` and `sha256sum`, then `scripts/fetch-assets.sh .assets` once. It downloads
  the pinned Typst binary, fonts and packages; tests fail without them.
* `poppler-utils` (`pdftotext`, `pdftoppm`), used by tests to look into PDFs.

## Before opening a pull request

```sh
gofmt -l cmd internal   # must print nothing
go vet ./...
golangci-lint run       # staticcheck is enabled in .golangci.yml
go test -race ./...
npx @redocly/cli lint api/openapi.yaml
docker build -t doc-renderer:dev . && scripts/smoke-test.sh doc-renderer:dev
```

## Guidelines

* The service knows nothing about particular documents. A new document is a new
  template directory, see [docs/templates.md](docs/templates.md), never a code change.
* Keep `api/openapi.yaml` in step with any change to the HTTP API. Tests check every
  response against it.
* Never log request data or raw Typst output, which can quote request data.
* To update Typst, a font or a package, change its version and SHA-256 in
  `scripts/fetch-assets.sh`. Dependabot does not cover these. A new Typst version can
  change the layout of documents: compare the output before and after.
* Use only fictional data in tests and examples.
* Code, comments and repository documentation are in English.
* Do not add organization-specific names, hostnames, accounts or internal URLs to the
  repo. Real templates live elsewhere.
* Releases are cut by publishing a GitHub Release that creates a `vX.Y.Z` tag
  (`vX.Y.Z-rc.N` for pre-releases). Breaking changes and upgrade notes go in the
  release description; there is no CHANGELOG file.
