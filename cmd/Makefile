# The binary layer: builds and runs cardout, and checks the commands' Go code.

include ../tests/go.mk

VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty 2>/dev/null || echo dev))
COMMIT  ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X github.com/cmj0121/cardout/internal/version.Version=$(VERSION) \
           -X github.com/cmj0121/cardout/internal/version.Commit=$(COMMIT)

.PHONY: all clean test cover build run

all:				# nothing to prepare

clean:				# remove the coverage profile
	rm -f coverage.out

test: gofmt govet cover		# run the layer's checks

cover: gocover			# run the Go tests with the coverage gate

build:				# build bin/cardout
	go build -ldflags "$(LDFLAGS)" -o ../bin/cardout ./cardout

run:				# run the server in the local environment
	cd .. && go run -ldflags "$(LDFLAGS)" ./cmd/cardout serve
