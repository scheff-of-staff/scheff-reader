# syntax=docker/dockerfile:1
# Multi-stage: static binary on distroless, non-root. Configuration is
# environment-only at run time; nothing secret is baked in.

FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/scheff-reader ./cmd/scheff-reader

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.source="https://github.com/scheff-of-staff/scheff-reader" \
      org.opencontainers.image.description="Daily reading list over a folder of Markdown" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/scheff-reader /scheff-reader
ENV READER_LISTEN=:8446
EXPOSE 8446
USER nonroot:nonroot
ENTRYPOINT ["/scheff-reader"]
