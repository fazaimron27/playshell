BINARY    := playshell
PKG       := ./cmd/playshell
OUT       := bin
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64

.PHONY: build test cross release

build:
	@mkdir -p $(OUT)
	go build -o $(OUT)/$(BINARY) $(PKG)

test:
	go test ./...

cross:
	@mkdir -p $(OUT)
	@for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		exe=""; if [ "$$os" = "windows" ]; then exe=".exe"; fi; \
		echo "building $(OUT)/$(BINARY)-$$os-$$arch$$exe (CGO_ENABLED=0)"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -o $(OUT)/$(BINARY)-$$os-$$arch$$exe $(PKG) || exit 1; \
	done

release: cross
	@mkdir -p dist
	@for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		exe=""; if [ "$$os" = "windows" ]; then exe=".exe"; fi; \
		staged=$(BINARY)-$(VERSION)-$$os-$$arch; \
		mkdir -p dist/$$staged; \
		cp $(OUT)/$(BINARY)-$$os-$$arch$$exe dist/$$staged/$(BINARY)$$exe; \
		tar -czf dist/$$staged.tar.gz -C dist $$staged; \
		echo "packaged dist/$$staged.tar.gz"; \
	done