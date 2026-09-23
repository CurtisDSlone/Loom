BIN := bin/loom
PKG := ./...

.PHONY: build test vet fmt check clean install

build:
	go build -o $(BIN) ./cmd/loom

test:
	go test $(PKG)

vet:
	go vet $(PKG)

fmt:
	gofmt -l -w .

# What CI runs, and what must pass before a commit. gofmt runs first: a formatting failure that
# arrives after the tests is easy to miss in the scrollback.
check:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet $(PKG)
	go test $(PKG)

install: build
	install -m 0755 $(BIN) $(HOME)/.local/bin/loom

clean:
	rm -rf bin
