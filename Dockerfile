# The default must match the Go version in go.mod; CI passes it explicitly.
ARG GO_VERSION=1.26.12

FROM golang:${GO_VERSION}-bookworm AS assets
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils && rm -rf /var/lib/apt/lists/*
COPY scripts/fetch-assets.sh /fetch-assets.sh
RUN /fetch-assets.sh /out

FROM golang:${GO_VERSION}-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
    -o /out/doc-renderer ./cmd/doc-renderer

# Pinned by digest so Dependabot can update it.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=assets /out /opt/doc-renderer
COPY --from=build /out/doc-renderer /doc-renderer
USER 65532:65532
EXPOSE 8080 9090
ENTRYPOINT ["/doc-renderer"]
