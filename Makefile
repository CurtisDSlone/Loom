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

# What CI runs, and what must pass before a commit.
check: vet
	gofmt -l . | tee /dev/stderr | (! read)
	go test $(PKG)

install: build
	install -m 0755 $(BIN) $(HOME)/.local/bin/loom

clean:
	rm -rf bin
