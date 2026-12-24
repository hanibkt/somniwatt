# SomniWatt build helpers.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
PKG := somniwatt-$(VERSION)-linux-amd64
GOFLAGS_REL := -trimpath -ldflags="-s -w"

.PHONY: build web test demo-server demo-agent package clean

# Build the server with web/out embedded, then put internal/webui/dist back as
# it was, so built files never show up as a git change.
# $(1) = environment for go build, $(2) = output file.
define build_server
@set -e; \
test -f web/out/index.html || { echo "web/out is missing; run 'make web'" >&2; exit 1; }; \
tmp=$$(mktemp -d); \
cp -R internal/webui/dist "$${tmp:?}/dist"; \
trap 'rm -rf internal/webui/dist; cp -R "$${tmp:?}/dist" internal/webui/dist; rm -rf "$${tmp:?}/dist"; rmdir "$${tmp:?}"' EXIT; \
trap 'exit 1' INT TERM; \
rm -rf internal/webui/dist; \
cp -R web/out internal/webui/dist; \
echo "go build $(2)"; \
$(1) go build $(GOFLAGS_REL) -o $(2) ./cmd/somniwatt-server
endef

web:
	cd web && npm ci && npm run build

# Binaries for this machine. Outside Linux the agent can only simulate.
build: web
	$(call build_server,CGO_ENABLED=0,bin/somniwatt-server)
	go build $(GOFLAGS_REL) -o bin/somniwatt-agent ./cmd/somniwatt-agent

test:
	go vet ./...
	go test ./...

demo-server:
	mkdir -p bin
	go run ./cmd/somniwatt-server -idle-after 30s -db bin/demo.db

demo-agent:
	go run ./cmd/somniwatt-agent -sim

# linux/amd64 tarball. The agent needs cgo: build on linux/amd64, or pass
# CC=<linux/amd64 C cross compiler>.
package: web
	@if [ "$$(go env GOHOSTOS)/$$(go env GOHOSTARCH)" != linux/amd64 ] && [ "$(origin CC)" = default ]; then \
		echo "make package needs linux/amd64, or CC=<cross compiler>" >&2; exit 1; fi
	mkdir -p bin/$(PKG)
	$(call build_server,CGO_ENABLED=0 GOOS=linux GOARCH=amd64,bin/$(PKG)/somniwatt-server)
	CC="$(CC)" CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build $(GOFLAGS_REL) -o bin/$(PKG)/somniwatt-agent ./cmd/somniwatt-agent
	cp packaging/install.sh README.md LICENSE NOTICE bin/$(PKG)/
	sh packaging/licenses.sh >bin/$(PKG)/THIRD_PARTY_LICENSES
	chmod 755 bin/$(PKG)/install.sh
	COPYFILE_DISABLE=1 tar -C bin -czf bin/$(PKG).tar.gz $(PKG)

clean:
	rm -rf ./bin ./web/out ./web/.next
