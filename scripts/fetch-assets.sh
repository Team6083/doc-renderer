#!/bin/sh
# Downloads the pinned Typst binary, fonts and Typst packages into a directory:
#
#   scripts/fetch-assets.sh <directory>
#
# Used by the Dockerfile, CI and local development. Every download is checked
# against a SHA-256 hash in this file. When changing a version, change its hash.
set -eu

TYPST_VERSION=0.15.1
TYPST_SHA256=a6d077d0a95eed5a2eba715b2dae06be954f624ccbf85758a03f389ded33118c

TIAOMA_VERSION=0.4.0
TIAOMA_SHA256=d58ea5286208947a941e7b9acceeda67226dc03fbbb922bce8c42f40d830a0bc

# Commit of the notofonts/noto-cjk tag Sans2.004.
NOTO_COMMIT=523d033d6cb47f4a80c58a35753646f5c3608a78
NOTO_REGULAR_SHA256=dce08bd4fd91aa8aa76ed8fea4b694c2dfb8550f67871e326843212ddbeb88b4
NOTO_BOLD_SHA256=3ee160e5015106e3ec1a394301df54fa9bbbf8a251519984aec5c0abc50840c0
NOTO_LICENSE_SHA256=6a73f9541c2de74158c0e7cf6b0a58ef774f5a780bf191f2d7ec9cc53efe2bf2

[ $# -eq 1 ] || { echo "usage: $0 <directory>" >&2; exit 2; }
out=$1
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# fetch <url> <sha256> <file>
fetch() {
	curl -fsSL --retry 3 -o "$3" "$1"
	echo "$2  $3" | sha256sum -c - >/dev/null || { echo "checksum mismatch: $1" >&2; exit 1; }
}

mkdir -p "$out/bin" "$out/fonts" "$out/licenses/typst" "$out/licenses/noto-sans-cjk"

fetch "https://github.com/typst/typst/releases/download/v$TYPST_VERSION/typst-x86_64-unknown-linux-musl.tar.xz" \
	"$TYPST_SHA256" "$tmp/typst.tar.xz"
mkdir "$tmp/typst"
tar -xJf "$tmp/typst.tar.xz" -C "$tmp/typst" --strip-components=1
install -m 0755 "$tmp/typst/typst" "$out/bin/typst"
install -m 0644 "$tmp/typst/LICENSE" "$tmp/typst/NOTICE" "$out/licenses/typst/"

noto="https://raw.githubusercontent.com/notofonts/noto-cjk/$NOTO_COMMIT/Sans"
fetch "$noto/OTF/TraditionalChinese/NotoSansCJKtc-Regular.otf" "$NOTO_REGULAR_SHA256" "$tmp/Regular.otf"
fetch "$noto/OTF/TraditionalChinese/NotoSansCJKtc-Bold.otf" "$NOTO_BOLD_SHA256" "$tmp/Bold.otf"
fetch "${noto%/Sans}/LICENSE" "$NOTO_LICENSE_SHA256" "$tmp/noto-license"
install -m 0644 "$tmp/Regular.otf" "$out/fonts/NotoSansCJKtc-Regular.otf"
install -m 0644 "$tmp/Bold.otf" "$out/fonts/NotoSansCJKtc-Bold.otf"
install -m 0644 "$tmp/noto-license" "$out/licenses/noto-sans-cjk/LICENSE"

# The package archive carries its own license files.
fetch "https://packages.typst.org/preview/tiaoma-$TIAOMA_VERSION.tar.gz" "$TIAOMA_SHA256" "$tmp/tiaoma.tar.gz"
pkg="$out/packages/preview/tiaoma/$TIAOMA_VERSION"
mkdir -p "$pkg"
tar -xzf "$tmp/tiaoma.tar.gz" -C "$pkg" --no-same-owner
chmod -R u+rwX,go+rX "$out"
