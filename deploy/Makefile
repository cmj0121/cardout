# The deployment layer: the Docker image, the compose stack and the service files.

.PHONY: all clean test cover up down rollback export import backup restore

# These reach compose.sh through the environment and as typed: $(value) keeps make from expanding
# a $ in them, and the recipes read them as "$$FILE", so the shell never parses them either.
override CONFIRM := $(value CONFIRM)
override FILE := $(value FILE)
override ON_CONFLICT := $(value ON_CONFLICT)
override RELEASE := $(value RELEASE)
override REPLACE_DAMAGED := $(value REPLACE_DAMAGED)
export CONFIRM FILE ON_CONFLICT RELEASE REPLACE_DAMAGED

all:				# nothing to prepare

clean:				# nothing to remove

test:				# test compose.sh, backup.sh and upgrade.sh against a stub docker
	bash upgrade_test.sh
	bash compose_test.sh

cover:				# no coverage to measure

up:				# build and start CardOut, or switch to the new build; RELEASE=X.Y.Z with CARDOUT_COMPOSE_FILE
	bash compose.sh up "$$RELEASE"

down:				# stop and remove containers, keep data volumes
	bash compose.sh down

rollback:			# go back to the version before the last make up; CONFIRM=<image> to run it
	bash compose.sh rollback "$$CONFIRM"

export:				# write the board to FILE
	bash compose.sh export "$$FILE"

import:				# read FILE; ON_CONFLICT=replace to replace
	bash compose.sh import "$$FILE" "$$ON_CONFLICT"

backup:				# copy the whole database to FILE
	bash compose.sh backup "$$FILE"

restore:			# restore the backup FILE; REPLACE_DAMAGED=1 over a damaged SQLite database
	bash compose.sh restore "$$FILE" "$$REPLACE_DAMAGED"
