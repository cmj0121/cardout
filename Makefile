SUBDIR :=

VERSION ?= 0.1.0
COMMIT  ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X github.com/cmj0121/cardout/internal/version.Version=$(VERSION) \
           -X github.com/cmj0121/cardout/internal/version.Commit=$(COMMIT)

.PHONY: all clean test run build upgrade help $(SUBDIR)

all: $(SUBDIR) 		# default action
	@[ -f .git/hooks/pre-commit ] || pre-commit install --install-hooks
	@git config commit.template .git-commit-template

clean: $(SUBDIR)	# clean-up environment
	@find . -name '*.sw[po]' -delete
	rm -rf bin/

test:				# run test
	pre-commit run --all-files
	test -z "$$(gofmt -l .)"
	go vet ./...
	go test ./...
	node --test web/static/js/

run:				# run in the local environment
	go run -ldflags "$(LDFLAGS)" ./cmd/cardout serve

build:				# build the binary/library
	go build -ldflags "$(LDFLAGS)" -o bin/cardout ./cmd/cardout

upgrade:			# upgrade all the necessary packages
	pre-commit autoupdate

help:				# show this message
	@printf "Usage: make [OPTION]\n"
	@printf "\n"
	@perl -nle 'print $$& if m{^[\w-]+:.*?#.*$$}' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?#"} {printf "    %-18s %s\n", $$1, $$2}'

$(SUBDIR):
	$(MAKE) -C $@ $(MAKECMDGOALS)
