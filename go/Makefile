# build: the crew binaries in ../bin/<os>-<arch>/, which bin/crew runs before fetching a release; dist: the release assets in ../dist/ with SHA256SUMS.
# The toolchain is go.mod's, so the same source builds the same bytes on any host.
export GOTOOLCHAIN := $(shell awk '/^toolchain/{print $$2}' go.mod)
FLAGS := -trimpath -buildvcs=false -ldflags='-s -w'

.PHONY: build dist test check
build:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(FLAGS) -o ../bin/darwin-arm64/crew ./cmd/crew
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(FLAGS) -o ../bin/linux-amd64/crew ./cmd/crew

dist: build
	mkdir -p ../dist
	cp ../bin/darwin-arm64/crew ../dist/crew-darwin-arm64
	cp ../bin/linux-amd64/crew ../dist/crew-linux-amd64
	cd ../dist && { sha256sum crew-* 2>/dev/null || shasum -a 256 crew-*; } > SHA256SUMS

test:
	go test -race ./...

check:
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test -race ./...
