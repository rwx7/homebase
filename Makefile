.PHONY: install install-upx

install:
	go install

# Install like `go install`, but with a size-reduced binary: stripped build,
# compressed in place with upx (self-extracting; no upx needed to run).
# Falls back to an uncompressed install when upx is absent.
GOBIN := $(shell go env GOBIN)
ifeq ($(GOBIN),)
GOBIN := $(shell go env GOPATH)/bin
endif

install-upx:
	go build -trimpath -ldflags="-s -w" -o homebase .
	@if command -v upx >/dev/null 2>&1; then \
		upx --best --lzma homebase; \
	else \
		echo "warn: upx not found, installing uncompressed (make install-upx saves ~3x size)"; \
	fi
	@mkdir -p $(GOBIN)
	@install -m 755 homebase $(GOBIN)/homebase
	@rm homebase
	@ls -l $(GOBIN)/homebase
