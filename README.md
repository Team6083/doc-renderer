# doc-renderer

An internal HTTP service that turns JSON into PDF. A caller names a template and posts its
data; the service checks the data, typesets it with [Typst](https://typst.app) and returns
the PDF in the response. Nothing is stored.

A new document type is a new template directory, without any change to the service. It does
not issue document numbers, calculate amounts, or track approvals: that is up to the caller.

## API

| Method and path | Purpose |
| --- | --- |
| `POST /api/v1/render/{template}?version={n}` | Render a PDF. The body is the template data. |
| `GET /api/v1/templates` | List templates and their versions. |
| `GET /api/v1/templates/{template}/schema?version={n}` | JSON Schema of a template's data. |

`version` is required, so a new template version never changes what a caller gets. Every
request needs a bearer token with the audience `doc-renderer-api` and the `render` role; see
[docs/keycloak.md](docs/keycloak.md). The full contract is [api/openapi.yaml](api/openapi.yaml).

Errors have the form `{"error": {"code": "...", "message": "...", "details": {}}}`. With
`invalid_request`, `details.fields` lists every problem as `{field, code, message}`. Worth
handling:

| Status, code | Meaning |
| --- | --- |
| 400 `invalid_request` | The data does not match the schema, or has a character the font cannot print (field code `unsupported_character`). |
| 503 `renderer_busy` | All render slots stayed occupied. Try again later. |
| 504 `render_timeout` | Rendering took longer than `RENDER_TIMEOUT`. |

### curl

```sh
TOKEN=$(curl -fsS -u "$CLIENT_ID:$CLIENT_SECRET" -d grant_type=client_credentials \
  "$OIDC_ISSUER/protocol/openid-connect/token" | jq -r .access_token)

curl -fsS -o receipt.pdf \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  --data @examples/templates/receipt/v1/sample.json \
  "http://localhost:8080/api/v1/render/receipt?version=1"
```

### Go

```go
// NewClient returns a client that gets and refreshes its own tokens
// (golang.org/x/oauth2/clientcredentials).
func NewClient(ctx context.Context, issuer, id, secret string) *http.Client {
	cc := clientcredentials.Config{
		ClientID: id, ClientSecret: secret,
		TokenURL:  issuer + "/protocol/openid-connect/token",
		AuthStyle: oauth2.AuthStyleInHeader,
	}
	c := cc.Client(ctx)
	c.Timeout = 5 * time.Second
	return c
}

func RenderReceipt(ctx context.Context, c *http.Client, baseURL string, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		baseURL+"/api/v1/render/receipt?version=1", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct{ Code, Message string }
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		return nil, fmt.Errorf("doc-renderer: %s: %s: %s", resp.Status, e.Error.Code, e.Error.Message)
	}
	return io.ReadAll(resp.Body)
}
```

## Running it

With Docker Compose and a Keycloak realm:

```sh
cd examples
OIDC_ISSUER=https://keycloak.example.com/realms/example docker compose up --build
```

From source, on Linux x86-64:

```sh
scripts/fetch-assets.sh .assets   # Typst, fonts, packages; once
cp .env.example .env              # edit
set -a; . ./.env; set +a
go run -ldflags "-X main.assetsDir=$PWD/.assets" ./cmd/doc-renderer
```

The API listens on `:8080`; `/healthz`, `/readyz` and `/metrics` are on `:9090`.

## Documentation

* [docs/configuration.md](docs/configuration.md): environment variables, deployment notes, metrics.
* [docs/templates.md](docs/templates.md): writing templates.
* [docs/keycloak.md](docs/keycloak.md): Keycloak clients, mappers and roles.
* [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md).

## License

Apache-2.0. See [LICENSE](LICENSE). The image also contains Typst (Apache-2.0), Noto Sans CJK
(SIL Open Font License 1.1) and the tiaoma Typst package (MIT, with Zint under BSD-3-Clause);
their license files are in `/opt/doc-renderer`.
