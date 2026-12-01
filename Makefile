VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# web/node_modules can hold Go files of its own; keep them out of ./...
GOPKGS = $(shell go list ./... | grep -v /node_modules/)

.PHONY: check build web-deps web-build contract contract-qbit demo release faults

web-deps:
	cd web && npm ci

# web/dist is git-ignored but embedded by web/embed.go, so it must exist
# before any Go step compiles the web package.
web-build: web-deps
	cd web && npm run build

check: web-build
	@unformatted=$$(gofmt -l $$(find . -name '*.go' -not -path './web/node_modules/*')); \
	if [ -n "$$unformatted" ]; then echo "gofmt would change:"; echo "$$unformatted"; exit 1; fi
	go vet $(GOPKGS)
	go test $(GOPKGS)
	cd web && npm run lint
	cd web && npm run typecheck
	cd web && npm test -- --run

build: web-build
	go build -ldflags "-X main.version=$(VERSION)" -o bin/agos ./cmd/agos

# The contract test runs the client and the mover against a real rtorrent in
# Docker, once per version. It is not part of check: the images take minutes
# to build. CI builds the images itself (with a layer cache) and sets
# CONTRACT_BUILD=0.
CONTRACT_VERSIONS ?= 0.15.5 0.16.28
CONTRACT_BUILD ?= 1

# The containers carry the label agos-contract. They are removed when the run
# ends however it ends (a failed or timed-out test run does not get to clean up
# after itself), and any left by an earlier killed run are removed first.
contract:
	@set -e; \
	cleanup() { docker ps -aq --filter label=agos-contract | xargs docker rm -f >/dev/null 2>&1 || true; docker volume ls -q --filter label=agos-contract | xargs docker volume rm >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT INT TERM; cleanup; \
	if [ "$(CONTRACT_BUILD)" = 1 ]; then \
	  for v in $(CONTRACT_VERSIONS); do \
	    docker build --build-arg RTORRENT_VERSION=$$v -t agos-rtorrent:$$v test/contract; \
	  done; \
	fi; \
	for v in $(CONTRACT_VERSIONS); do \
	  echo "== rtorrent $$v"; \
	  AGOS_RTORRENT_VERSION=$$v go test -tags contract -count=1 -timeout 15m ./test/contract/; \
	done

# The qBittorrent client against a real qBittorrent in Docker, once per pinned
# image: the newest 4.6.x and the newest 5.x when the suite was written. The
# tags are exact; see test/contract/qbit/README.md. Like contract, it is not
# part of check, and the containers carry the same label, so one clean-up
# handles both.
QBIT_IMAGES ?= qbittorrentofficial/qbittorrent-nox:4.6.7-1 qbittorrentofficial/qbittorrent-nox:5.3.1-1

contract-qbit:
	@set -e; \
	cleanup() { docker ps -aq --filter label=agos-contract | xargs docker rm -f >/dev/null 2>&1 || true; docker volume ls -q --filter label=agos-contract | xargs docker volume rm >/dev/null 2>&1 || true; }; \
	trap cleanup EXIT INT TERM; cleanup; \
	for i in $(QBIT_IMAGES); do \
	  docker image inspect $$i >/dev/null 2>&1 || docker pull $$i; \
	done; \
	for i in $(QBIT_IMAGES); do \
	  echo "== $$i"; \
	  AGOS_QBITTORRENT_IMAGE=$$i go test -tags contract -count=1 -timeout 15m ./test/contract/qbit/; \
	done

# Builds for every platform the release ships. The interface is embedded, and
# CGO is off, so each file runs on a bare machine. fakert is the stand-in
# rtorrent for trying Agos without one.
RELEASE_TARGETS = linux/amd64 linux/arm64 darwin/arm64

release: web-build
	mkdir -p dist
	@set -e; for t in $(RELEASE_TARGETS); do \
	  os=$${t%/*}; arch=$${t#*/}; \
	  echo "== $$os/$$arch"; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$(VERSION)" -o dist/agos-$$os-$$arch ./cmd/agos; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "-s -w" -o dist/fakert-$$os-$$arch ./cmd/fakert; \
	done
	python3 scripts/notices.py dist/agos-linux-amd64 dist/THIRD-PARTY-NOTICES.txt
	cp LICENSE dist/LICENSE.txt
	cd dist && shasum -a 256 agos-* fakert-* > SHA256SUMS
	@ls -l dist

# agos with 6,000 made-up torrents and a rtorrent that freezes for 45 s every
# two minutes, at http://127.0.0.1:8177 (the first visit creates the login).
# Nothing here touches a real rtorrent. Ctrl-C stops both. The login and
# settings are kept in ./agos-demo between runs; delete that folder to start over.
DEMO_COUNT ?= 6000
DEMO_LISTEN ?= 127.0.0.1:8177
DEMO_DIR ?= agos-demo
demo: build
	go build -o bin/fakert ./cmd/fakert
	@set -e; mkdir -p $(DEMO_DIR); \
	trap 'kill $$(jobs -p) 2>/dev/null || true' EXIT INT TERM; \
	./bin/fakert --count $(DEMO_COUNT) --listen unix:$(DEMO_DIR)/rt.sock --stall-every 2m --stall-for 45s & \
	./bin/agos --rtorrent unix:$(DEMO_DIR)/rt.sock --listen $(DEMO_LISTEN) --data $(DEMO_DIR)/data & \
	echo "Open http://$(DEMO_LISTEN)"; wait

# The fault scenarios: Agos is run as a program against a fake rtorrent that
# freezes, loses replies, refuses connections and restarts, and what is left
# behind is checked from outside. They also run in `make check`.
faults:
	go test -count=1 -timeout 10m -v ./test/faults/
