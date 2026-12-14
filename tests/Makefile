# The testing layer: the end-to-end and load tests, the kit they run a real server with,
# and the Go check tooling the other layers include (go.mk, cover.sh).

include go.mk

.PHONY: all clean test cover test-pg e2e stress

all:				# nothing to prepare

clean:				# remove the coverage profile
	rm -f coverage.out

test: gofmt govet cover		# run the layer's checks

cover: gocover			# run the kit's and the load tester's unit tests with the coverage gate

test-pg:			# run every Go test against PostgreSQL in CARDOUT_TEST_PG_DSN
	@[ -n "$$CARDOUT_TEST_PG_DSN" ] || { echo "test-pg: set CARDOUT_TEST_PG_DSN, e.g. postgres://postgres@localhost:5432/cardout_test?sslmode=disable" >&2; exit 1; }
	cd .. && go test ./...

e2e:				# run the browser and agent e2e tests on SQLite, and PostgreSQL with CARDOUT_TEST_PG_DSN
	bash e2e.sh

stress:				# load-test cardout; DB=postgres (CARDOUT_STRESS_PG_DSN), STRESS_ARGS=--set=...
	cd .. && go run ./tests/stress --db $(or $(DB),sqlite) $(STRESS_ARGS)
