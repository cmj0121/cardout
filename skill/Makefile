# The skill layer: the agent instructions and the Go package that embeds and renders them.

include ../tests/go.mk

.PHONY: all clean test cover

all:				# nothing to prepare

clean:				# remove the coverage profile
	rm -f coverage.out

test: gofmt govet cover		# run the layer's checks

cover: gocover			# run the Go tests with the coverage gate
