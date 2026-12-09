# Release image for ghcr.io/zon/octoba.

FROM --platform=linux/amd64 golang:1.27.5-alpine3.25@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS build

ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -buildvcs=false \
    -trimpath \
    -ldflags="-s -w -X github.com/zon/octoba/internal/version.Version=${VERSION}" \
    -o /out/octoba \
    ./cmd/octoba

FROM --platform=linux/amd64 gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

LABEL org.opencontainers.image.source="https://github.com/zon/octoba"
LABEL org.opencontainers.image.description="Create container event flows with Argo Workflows and NATS."

COPY --from=build /out/octoba /usr/local/bin/octoba

ENV PATH=/usr/local/bin:${PATH}

ENTRYPOINT ["/usr/local/bin/octoba"]
