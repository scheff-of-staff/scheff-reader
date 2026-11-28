# syntax=docker/dockerfile:1
# Multi-stage: static binary on distroless, non-root. Configuration is
# environment-only at run time; nothing secret is baked in.

FROM golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/scheff-reader ./cmd/scheff-reader

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/scheff-reader /scheff-reader
ENV READER_LISTEN=:8446
EXPOSE 8446
USER nonroot:nonroot
ENTRYPOINT ["/scheff-reader"]
