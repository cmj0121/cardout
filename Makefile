SUBDIR :=

VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty 2>/dev/null || echo dev))
COMMIT  ?= $(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
LDFLAGS := -X github.com/cmj0121/cardout/internal/version.Version=$(VERSION) \
           -X github.com/cmj0121/cardout/internal/version.Commit=$(COMMIT)

.PHONY: all clean test cover test-pg e2e stress run build upgrade help up down export import backup restore $(SUBDIR)

all: $(SUBDIR) 		# default action
	@[ -f .git/hooks/pre-commit ] || pre-commit install --install-hooks
	@git config commit.template .git-commit-template

clean: $(SUBDIR)	# clean-up environment
	@find . -name '*.sw[po]' -delete
	rm -rf bin/ coverage.out

test:				# run test
	pre-commit run --all-files
	test -z "$$(gofmt -l .)"
	go vet ./...
	$(MAKE) cover
	bash scripts/compose_test.sh

cover:				# run Go and JS tests, fail below COVER_MIN% (default 85)
	bash scripts/coverage.sh

test-pg:			# run the Go tests against PostgreSQL in CARDOUT_TEST_PG_DSN
	@[ -n "$$CARDOUT_TEST_PG_DSN" ] || { echo "test-pg: set CARDOUT_TEST_PG_DSN, e.g. postgres://postgres@localhost:5432/cardout_test?sslmode=disable" >&2; exit 1; }
	go test ./...

e2e:				# run the browser and agent e2e tests on SQLite, and PostgreSQL with CARDOUT_TEST_PG_DSN
	bash scripts/e2e.sh

stress:				# load-test cardout; DB=postgres (CARDOUT_STRESS_PG_DSN), STRESS_ARGS=--set=...
	go run ./cmd/cardout-stress --db $(or $(DB),sqlite) $(STRESS_ARGS)

run:				# run in the local environment
	go run -ldflags "$(LDFLAGS)" ./cmd/cardout serve

build:				# build the binary/library
	go build -ldflags "$(LDFLAGS)" -o bin/cardout ./cmd/cardout

upgrade:			# upgrade all the necessary packages
	pre-commit autoupdate

up:				# build and start CardOut, or switch to the new build
	bash scripts/compose.sh up

down:				# stop and remove containers, keep data volumes
	bash scripts/compose.sh down

export:				# write the board to FILE
	bash scripts/compose.sh export "$(FILE)"

import:				# read FILE; ON_CONFLICT=replace to replace
	bash scripts/compose.sh import "$(FILE)" "$(ON_CONFLICT)"

backup:				# copy the whole SQLite database to FILE
	bash scripts/compose.sh backup "$(FILE)"

restore:			# replace the SQLite database with the backup FILE
	bash scripts/compose.sh restore "$(FILE)"

help:				# show this message
	@printf "Usage: make [OPTION]\n"
	@printf "\n"
	@perl -nle 'print $$& if m{^[\w-]+:.*?#.*$$}' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?#"} {printf "    %-18s %s\n", $$1, $$2}'

$(SUBDIR):
	$(MAKE) -C $@ $(MAKECMDGOALS)
