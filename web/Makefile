# The board layer: the embedded web assets, their Go package and the JavaScript tests.

include ../tests/go.mk

COVER_MIN ?= 85

.PHONY: all clean test cover jscover

all:				# nothing to prepare

clean:				# remove the coverage profile
	rm -f coverage.out

test: gofmt govet cover		# run the layer's checks

cover: gocover jscover		# run the Go and JavaScript tests with the coverage gate

jscover:			# run the JavaScript tests, fail below COVER_MIN% of lines
	node --test --experimental-test-coverage --test-coverage-lines=$(COVER_MIN) static/js/
