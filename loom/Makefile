# The Go source lives here; the harness it runs (recipes, tools, context, kb) is the parent
# directory, which is also the loom root. Build outputs and the code map go there, beside the
# harness, so `./bin/loom lint` works from the root with no --root.
OUT := ..
BIN := $(OUT)/bin/loom
PKG := ./...

.PHONY: build test vet fmt check clean install index find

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
	go run ./cmd/codeindex -check -src . -out $(OUT)

# The code map, by what the source says it is FOR rather than by identifier.
index:
	go run ./cmd/codeindex -src . -out $(OUT)

# make find W="cut window fit"
find:
	@go run ./cmd/codeindex -find -src . -out $(OUT) $(W)

install: build
	install -m 0755 $(BIN) $(HOME)/.local/bin/loom

clean:
	rm -rf $(OUT)/bin
