# Configuration

doc-renderer is configured only through environment variables. An empty value is
treated as unset. At startup every setting is validated, all problems are printed
together to stderr, and the process exits with status 1. The templates are checked
next, in the same way, and each is rendered once with its sample data. On success one
`starting` log line prints the effective configuration. The service has no secrets.

Formats:

* **Duration**: Go syntax (`30s`, `5m`, `1500ms`) plus a `d` unit for days (`90d`).
* **Role list**: comma-separated; whitespace around entries is trimmed. An entry without
  a colon is a realm role and `client-id:role` is a client role. A token matches if it
  has any one entry.

| Variable | Default | Required | Format | Meaning |
| --- | --- | --- | --- | --- |
| `LISTEN_ADDR` | `:8080` | no | `host:port` | Address of the API. |
| `METRICS_LISTEN_ADDR` | `:9090` | no | `host:port` or `off` | Address of the ops server (`/healthz`, `/readyz`, `/metrics`). `off` disables it. |
| `LOG_LEVEL` | `info` | no | `debug`, `info`, `warn`, `error` | Log level. Other values are rejected. |
| `SHUTDOWN_TIMEOUT` | `30s` | no | positive duration | How long in-flight requests may run after SIGTERM. |
| `OIDC_ISSUER` | none | yes | `http(s)` URL | Issuer URL of the Keycloak realm. Discovery and signing keys are fetched on the first token, so the service starts even if the identity provider is down. Once the keys are 15 minutes old, the next request triggers a background reload, after which a key removed from the realm is no longer accepted. Requests that arrive before the reload finishes still use the cached keys. If the reload fails or returns no usable signing keys, the cached keys stay in use and a warning is logged. |
| `OIDC_AUDIENCE` | none | yes | string | Value the access token's `aud` must contain (`doc-renderer-api`). |
| `OIDC_CLOCK_SKEW` | `60s` | no | non-negative duration | Tolerance for `exp` and `nbf`. |
| `ALLOWED_ROLES` | unset (no restriction) | no, but set it | role list | Roles that may use the service, normally `doc-renderer-api:render`. Others get 403 `missing_role`. A caller with an allowed role may use every template. |
| `TEMPLATES_DIR` | none | yes | directory | Template root, see [templates.md](templates.md). Read once at startup: restart to pick up changes. |
| `RENDER_TIMEOUT` | `4s` | no | positive duration | Limit for waiting for a render slot plus compiling. Keep it below the callers' own timeout. |
| `RENDER_CONCURRENCY` | `2` | no | positive integer | Documents compiled at the same time. Further requests wait, then get 503 `renderer_busy`. |

## Running it

* Do not expose the ops port through an ingress.
* The root file system can be read-only. `/tmp` must be writable: each render uses a
  temporary directory there, holding the request data until the render ends. Mount an
  `emptyDir` with a size limit.
* Outgoing connections are only needed to the identity provider (and DNS).
* `/readyz` answers 503 only while shutting down. The ports open after all templates are
  loaded and have rendered their sample, and the identity provider is not checked.
* After SIGTERM the service keeps accepting requests for 5 seconds, then waits up to
  `SHUTDOWN_TIMEOUT`. Set `terminationGracePeriodSeconds` higher than the sum.
* The Typst binary, fonts and packages are part of the image, in `/opt/doc-renderer`.

## Metrics

| Metric | Labels |
| --- | --- |
| `doc_renderer_http_requests_total` | `route`, `method`, `status` (499: the caller disconnected) |
| `doc_renderer_http_request_duration_seconds` | `route`, `method` |
| `doc_renderer_render_duration_seconds` | `template`, `version`; successful renders, without waiting for a slot |
| `doc_renderer_render_failures_total` | `template`, `version`, `reason` (`busy`, `timeout`, `canceled`, `compile_error`, `internal`) |

The Go runtime and process collectors are registered as well.
