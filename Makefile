# Homebrew FM — build & deploy
#
# Local dev runs on your workstation; the Pi target cross-compiles a static
# ARMv6 binary (Raspberry Pi Zero W) with no runtime dependencies.

BINARY      := radiod
PKG         := ./cmd/radiod
PI_BINARY   := radiod-pi
PI64_BINARY := radiod-pi64

# Deploy target — override on the command line, e.g.:
#   make deploy PI=pi@radio.local
PI          ?= pi@raspberrypi.local
PI_DIR      ?= ~/radio

.PHONY: all build test vet fmt check build-pi build-pi64 release-bins deploy clean tidy

all: check build

build:
	go build -o $(BINARY) $(PKG)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

check: vet test

# Static ARMv6 build for the original Pi Zero W. CGO disabled => no libc dependency.
# Runs on every Pi (lowest common denominator).
build-pi:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -ldflags="-s -w" -o $(PI_BINARY) $(PKG)

# Static ARM64 build for 64-bit Raspberry Pi OS (Pi Zero 2 W, Pi 3/4/5). Faster
# than the ARMv6 binary on those boards.
build-pi64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o $(PI64_BINARY) $(PKG)

# Both release binaries, named as the installer expects to download them.
release-bins: build-pi build-pi64

# Copy the binary + example config to the Pi.
deploy: build-pi
	scp $(PI_BINARY) $(PI):$(PI_DIR)/radiod
	scp configs/config.example.toml $(PI):$(PI_DIR)/config.toml

tidy:
	go mod tidy

clean:
	rm -f $(BINARY) $(PI_BINARY)
