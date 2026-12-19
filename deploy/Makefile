# The deployment layer: the Docker image, the compose stack and the service files.

.PHONY: all clean test cover up down rollback export import backup restore

# CONFIRM reaches compose.sh through the environment, so the shell never parses its value.
export CONFIRM

all:				# nothing to prepare

clean:				# nothing to remove

test:				# test compose.sh against a stub docker
	bash compose_test.sh

cover:				# no coverage to measure

up:				# build and start CardOut, or switch to the new build
	bash compose.sh up

down:				# stop and remove containers, keep data volumes
	bash compose.sh down

rollback:			# go back to the version before the last make up; CONFIRM=<image> to run it
	bash compose.sh rollback "$$CONFIRM"

export:				# write the board to FILE
	bash compose.sh export "$(FILE)"

import:				# read FILE; ON_CONFLICT=replace to replace
	bash compose.sh import "$(FILE)" "$(ON_CONFLICT)"

backup:				# copy the whole SQLite database to FILE
	bash compose.sh backup "$(FILE)"

restore:			# restore the backup FILE; REPLACE_DAMAGED=1 over a damaged database
	bash compose.sh restore "$(FILE)" "$(REPLACE_DAMAGED)"
