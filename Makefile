# The whole project: each layer in SUBDIR has its own Makefile, and all, clean, test and
# cover run in every layer. The other targets belong to one layer and are passed to it.
#
#   cmd       the cardout binary        internal  the server's Go packages
#   web       the board                 skill     the agent skill
#   tests     e2e, stress and tooling   deploy    Docker, compose and service files

SUBDIR := cmd internal web skill tests deploy

.PHONY: all clean test cover lint upgrade help $(SUBDIR)
.PHONY: build run test-pg e2e stress up down rollback export import backup restore

# make would expand a $ in these, and $(shell) with it, when it passes them to a recipe; deploy/Makefile
# gets them as typed in MAKEFLAGS.
override CONFIRM := $(value CONFIRM)
override FILE := $(value FILE)
override ON_CONFLICT := $(value ON_CONFLICT)
override RELEASE := $(value RELEASE)
override REPLACE_DAMAGED := $(value REPLACE_DAMAGED)

all: $(SUBDIR) 		# default action
	@[ -f .git/hooks/pre-commit ] || pre-commit install --install-hooks
	@git config commit.template .git-commit-template

clean: $(SUBDIR)	# clean-up environment
	@find . -name '*.sw[po]' -delete
	rm -rf bin/

test: lint $(SUBDIR)	# run every check of every layer

cover: $(SUBDIR)	# run the tests of every layer, fail below COVER_MIN% (default 85)

lint:				# run the pre-commit hooks on every file
	pre-commit run --all-files

build run:			# build bin/cardout, or run it in the local environment
	@$(MAKE) -C cmd $@

test-pg e2e stress:		# the PostgreSQL, end-to-end and load tests (see tests/Makefile)
	@$(MAKE) -C tests $@

up down rollback export import backup restore:	# the Docker deployment (see deploy/Makefile)
	@$(MAKE) -C deploy $@

upgrade:			# upgrade all the necessary packages
	pre-commit autoupdate

help:				# show this message
	@printf "Usage: make [OPTION]\n"
	@printf "\n"
	@perl -nle 'print $$& if m{^[\w -]+:.*?#.*$$}' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?#"} {printf "    %-40s %s\n", $$1, $$2}'

$(SUBDIR):
	@$(MAKE) -C $@ $(MAKECMDGOALS)
