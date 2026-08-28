BINDIR ?= $(HOME)/.local/bin

.PHONY: build gates install

build:
	go build -o yard .

# The gate block from CLAUDE.md. gofmt -l prints filenames and exits 0
# either way, so the wrapper turns any output into a failure.
gates:
	@unformatted=$$(gofmt -l .) || exit 1; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt: needs formatting:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go vet ./...
	go test ./...

install: build
	mkdir -p $(BINDIR)
	cp yard $(BINDIR)/yard
