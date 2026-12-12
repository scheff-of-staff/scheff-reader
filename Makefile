VERSION ?= 0.6.0
IMAGE   ?= ghcr.io/scheff-of-staff/scheff-reader

.PHONY: build test vet fmt fmt-check check run image release ship parity clean pii-scan

build:
	go build -trimpath -o bin/scheff-reader ./cmd/scheff-reader

test:
	go test ./...

vet:
	go vet ./...

# fmt rewrites every Go file in place; fmt-check only lists the ones gofmt
# would change, and fails if there are any.
fmt:
	gofmt -w .

fmt-check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt would change these files (run make fmt):"; echo "$$out"; exit 1; fi

check: fmt-check vet test

# Local run against a reading folder, no sign-in, plain http on
# localhost only. Example: make run ROOT=~/reading
ROOT ?= ./example
run: build
	mkdir -p $(ROOT)/07_Reading/queue $(ROOT)/06_Reference
	READER_ROOT=$(ROOT) READER_ALLOW_NO_AUTH=1 READER_LISTEN=127.0.0.1:8446 ./bin/scheff-reader

# Local single-arch image.
image:
	docker build -t $(IMAGE):$(VERSION) .

# Registry-free deploy: build an image for the server's platform and
# stream it over SSH into the server's Docker. No registry, no tokens.
# HOST is the server's SSH name: pass it (`make ship HOST=myserver`) or
# set it once in the gitignored local.mk (`HOST = myserver`).
PLATFORM ?= linux/amd64
-include local.mk
# Multi-arch image to the registry (needs `docker login ghcr.io`).
# ghcr reads the repo link and description of a multi-arch image from
# its index, so they go there as annotations as well as image labels.
SOURCE_URL ?= $(subst ghcr.io/,https://github.com/,$(IMAGE))
# `make release` pushes; the release workflow's dry run sets it empty.
RELEASE_OUTPUT ?= --push
release:
	docker buildx build --platform linux/amd64,linux/arm64 \
		--annotation "index:org.opencontainers.image.source=$(SOURCE_URL)" \
		--annotation "index:org.opencontainers.image.description=Daily reading list over a folder of Markdown" \
		--annotation "index:org.opencontainers.image.licenses=Apache-2.0" \
		-t $(IMAGE):$(VERSION) -t $(IMAGE):latest $(RELEASE_OUTPUT) .

ship:
	@test -n "$(HOST)" || { echo "set HOST: make ship HOST=<server>, or HOST = <server> in local.mk"; exit 2; }
	docker buildx build --platform $(PLATFORM) -t $(IMAGE):$(VERSION) --load .
	docker save $(IMAGE):$(VERSION) | gzip | ssh $(HOST) 'gunzip | docker load'

# Regenerate the parity goldens from the n8n workflows this package
# replaces (needs node and a scheffofstaff checkout). The goldens are
# committed; tests compare against them without node.
# The reading workflows were retired in scheffofstaff P3d (f31f681), so
# their goldens come from history: make parity WORKFLOWS_REF=f31f681^
# (saved_capture / saved_brief: capture and the brief stopped writing
# 07_Reading/ in P5a; take them from the commit before that change)
# (extracted into bin/parity-workflows, gitignored). Scenarios whose
# workflow file is missing keep their goldens.
SCHEFF ?= ../scheffofstaff
WORKFLOWS_REF ?=
parity:
ifneq ($(WORKFLOWS_REF),)
	mkdir -p bin/parity-workflows
	git -C $(SCHEFF) archive $(WORKFLOWS_REF) workflows | tar -x -C bin/parity-workflows
	node internal/store/testdata/parity/gen.js bin/parity-workflows/workflows internal/store/testdata/parity
else
	node internal/store/testdata/parity/gen.js $(SCHEFF)/workflows internal/store/testdata/parity
endif

clean:
	rm -rf bin

# Personal-data scan (patterns in the gitignored .pii-patterns, or
# $PII_PATTERNS in CI). Prints file and line numbers, never the match.
pii-scan:
	python3 scripts/pii_scan.py --summary
