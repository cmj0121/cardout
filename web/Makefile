# The board layer: the embedded web assets (static/), their Go package and the
# JavaScript tests (tests/).

include ../tests/go.mk

COVER_MIN ?= 85

.PHONY: all clean test cover jscover

all:				# nothing to prepare

clean:				# remove the coverage profile
	rm -f coverage.out

test: gofmt govet cover		# run the layer's checks

cover: gocover jscover		# run the Go and JavaScript tests with the coverage gate

# The gate counts the served sources only: without the include, node would also
# count the vendored library and the test support files.
jscover:			# run the JavaScript tests, fail below COVER_MIN% of source lines
	node --test --experimental-test-coverage --test-coverage-lines=$(COVER_MIN) \
		--test-coverage-include='static/js/**' tests/
