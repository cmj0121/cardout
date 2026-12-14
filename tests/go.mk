# The Go checks every layer with Go code shares: include it from the layer's Makefile.
# Each target works on the packages under the including Makefile's directory.

GO_MK_DIR := $(dir $(lastword $(MAKEFILE_LIST)))

.PHONY: gofmt govet gocover

gofmt:				# fail when a Go file is not gofmt-ed
	@test -z "$$(gofmt -l .)" || { gofmt -l . >&2; echo "gofmt: the files above need formatting" >&2; exit 1; }

govet:				# run go vet
	go vet ./...

gocover:			# run the Go tests, fail below COVER_MIN% (default 85)
	bash $(GO_MK_DIR)cover.sh
