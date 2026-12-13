GO ?= go
BIN := bin/planserver

.PHONY: build test lint run sync-web

# The server embeds a copy of ../programme-plan.html. Run this after changing the app; `make test` fails if the copy is stale.
sync-web:
	cp ../programme-plan.html internal/web/programme-plan.html

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/planserver

test:
	$(GO) test -race ./...

# vet, staticcheck and govulncheck must all be installed:
#   go install honnef.co/go/tools/cmd/staticcheck@latest
#   go install golang.org/x/vuln/cmd/govulncheck@latest
lint:
	$(GO) vet ./...
	staticcheck ./...
	govulncheck ./...

# Local development: http on localhost is allowed for APP_ORIGIN, but the __Host- session cookie still needs
# a browser that treats localhost as secure (Chrome and Firefox do).
APP_ORIGIN ?= http://localhost:8000
run:
	APP_ORIGIN=$(APP_ORIGIN) $(GO) run ./cmd/planserver serve
