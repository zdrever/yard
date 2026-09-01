BINDIR ?= $(HOME)/.local/bin

.PHONY: build gates install

build:
	go build -o yard .

# The gate block from CLAUDE.md. gofmt -l prints filenames and exits 0
# either way, so the wrapper turns any output into a failure. go mod tidy
# -diff needs no such wrapper: it exits non-zero on its own when go.mod/
# go.sum have drifted from what tidying would produce.
gates:
	@unformatted=$$(gofmt -l .) || exit 1; \
	if [ -n "$$unformatted" ]; then \
		echo "gofmt: needs formatting:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go mod tidy -diff
	go vet ./...
	go test ./...

# cp to a temp name then mv -f into place: copying directly onto an existing
# signed binary's inode leaves the kernel's code-signature cache stale for
# that vnode, and the next exec gets SIGKILLed even though codesign -v still
# reports the file valid. Going through a temp name gets the same fresh
# inode, and mv -f is an atomic rename, so a cp that fails partway (disk
# full, BINDIR not writable) leaves the previous working binary in place
# instead of no binary at all. mktemp gives the temp name a unique suffix so
# two concurrent `make install` runs against the same BINDIR don't collide
# on one another's temp file, chmod restores the mode mktemp's own umask
# strips, and the trap cleans the temp file up if the cp itself fails.
install: build
	mkdir -p $(BINDIR)
	tmp=$$(mktemp "$(BINDIR)/yard.XXXXXX") || exit 1; \
	trap 'rm -f "$$tmp"' EXIT; \
	cp yard "$$tmp" && chmod 0755 "$$tmp" && mv -f "$$tmp" $(BINDIR)/yard
