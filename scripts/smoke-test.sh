#!/bin/sh
# Renders the example templates with a built image under production-like
# restrictions: UID 65532, read-only root file system, no capabilities, and no
# network beyond loopback.
#
#   scripts/smoke-test.sh <image> [output directory]
set -eu
[ $# -ge 1 ] || { echo "usage: $0 <image> [output directory]" >&2; exit 2; }
image=$1
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
out=${2:-$tmp}
helper=doc-renderer-smoke-helper-$$
app=doc-renderer-smoke-$$
cleanup() {
	docker rm -f "$app" "$helper" >/dev/null 2>&1 || true
	rm -rf "$tmp"
}
trap cleanup EXIT

(cd "$root" && CGO_ENABLED=0 go build -o "$tmp/fakeissuer" ./internal/tools/fakeissuer)

# The helper owns a network namespace without any interface but loopback, and
# plays both the identity provider and the caller.
docker run -d --name "$helper" --network none -v "$tmp/fakeissuer:/fakeissuer:ro" curlimages/curl:8.17.0 /fakeissuer >/dev/null
docker run -d --name "$app" --network "container:$helper" \
	--user 65532:65532 --read-only --tmpfs /tmp:size=64m,mode=1777 --cap-drop ALL --security-opt no-new-privileges \
	-v "$root/examples/templates:/templates:ro" \
	-e OIDC_ISSUER=http://127.0.0.1:8081 -e OIDC_AUDIENCE=doc-renderer-api \
	-e ALLOWED_ROLES=doc-renderer-api:render -e TEMPLATES_DIR=/templates "$image" >/dev/null

call() { docker exec -i "$helper" curl -sS --max-time 20 "$@"; }

i=0
until call -f http://127.0.0.1:9090/readyz >/dev/null 2>&1; do
	i=$((i + 1))
	[ $i -lt 50 ] || { echo "the service did not become ready" >&2; docker logs "$app" >&2; exit 1; }
	sleep 0.2
done
token=$(docker logs "$helper" 2>/dev/null | head -n 1)

for t in receipt borrow-request; do
	call -f -H "Authorization: Bearer $token" -H "Content-Type: application/json" --data-binary @- \
		"http://127.0.0.1:8080/api/v1/render/$t?version=1" \
		<"$root/examples/templates/$t/v1/sample.json" >"$out/$t.pdf" ||
		{ docker logs "$app" >&2; exit 1; }
	[ "$(head -c 5 "$out/$t.pdf")" = "%PDF-" ] || { echo "$t: not a PDF" >&2; exit 1; }
	echo "$t: $(wc -c <"$out/$t.pdf") bytes"
done

status=$(call -o /dev/null -w '%{http_code}' http://127.0.0.1:8080/api/v1/templates)
[ "$status" = 401 ] || { echo "without a token: $status, want 401" >&2; exit 1; }

docker stop -t 30 "$app" >/dev/null
code=$(docker inspect -f '{{.State.ExitCode}}' "$app")
[ "$code" = 0 ] || { echo "exit code after SIGTERM: $code, want 0" >&2; exit 1; }
echo ok
