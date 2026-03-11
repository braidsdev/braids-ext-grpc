VERSION := 0.1.0
BINARY  := braids-ext-grpc
PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64

.PHONY: build release checksums clean

build:
	go build -ldflags "-s -w -X main.version=$(VERSION)" -o $(BINARY) .

release: clean
	@for platform in $(PLATFORMS); do \
		os=$${platform%/*}; arch=$${platform#*/}; \
		echo "Building $$os/$$arch..."; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
		go build -ldflags "-s -w -X main.version=$(VERSION)" \
			-o dist/$(BINARY)_$${os}_$${arch} .; \
	done

checksums:
	cd dist && shasum -a 256 * > checksums.txt

clean:
	rm -rf dist/ $(BINARY)
