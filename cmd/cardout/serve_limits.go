// The limits serve reads from the environment: workspaces per user, worker share, grace days, repository review and rate limits.

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/fairpool"
	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/server"
)

// Workspace settings, read from the environment or .env.
const (
	workspacesEnv  = "CARDOUT_WORKSPACES_PER_USER"
	gitHostsEnv    = "CARDOUT_GIT_HOSTS"
	adminsEnv      = "CARDOUT_ADMINS"
	workerShareEnv = "CARDOUT_WORKER_SHARE"
	graceDaysEnv   = "CARDOUT_GRACE_DAYS"
)

// workspacesPerUser reads how many workspaces one login may own: server.DefaultWorkspaces when
// unset, which is 0 in service mode; 0 turns creating them off, but for the logins of adminsEnv.
func workspacesPerUser(service bool) (int, error) {
	v := strings.TrimSpace(os.Getenv(workspacesEnv))
	if v == "" {
		return server.DefaultWorkspaces(service), nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 0 or more", workspacesEnv, v)
	}
	return n, nil
}

// workerShare reads how many merge checks, and how many issue syncs, one workspace runs at a
// time: fairpool.DefaultShare when unset, else a whole number of 1 or more.
func workerShare() (int, error) {
	v := strings.TrimSpace(os.Getenv(workerShareEnv))
	if v == "" {
		return fairpool.DefaultShare, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 1 or more", workerShareEnv, v)
	}
	return n, nil
}

// graceDays reads how many days a workspace over its plan stays writable:
// core.DefaultGraceDays when unset, 0 to turn it read only at once.
func graceDays() (int, error) {
	v := strings.TrimSpace(os.Getenv(graceDaysEnv))
	if v == "" {
		return core.DefaultGraceDays, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s=%q is not a whole number of 0 or more", graceDaysEnv, v)
	}
	return n, nil
}

// repoReviewEnv, set to 1, makes each new repository wait for a CardOut admin's approval.
const repoReviewEnv = "CARDOUT_REPO_REVIEW"

// repoReview reads repoReviewEnv: 1 or 0, and unset is 1 in service mode. Outside service mode,
// which has no admin panel to approve from, it is off: unset silently, 1 with a warning. In
// service mode the review needs someone to approve, so it is refused while adminsEnv is empty.
func repoReview(logger zerolog.Logger, service bool) (bool, error) {
	switch v := os.Getenv(repoReviewEnv); v {
	case "0":
		return false, nil
	case "":
		if !service {
			return false, nil
		}
	case "1":
		if !service {
			logger.Warn().Msg("repository review is off: " + repoReviewEnv + " is read in service mode only")
			return false, nil
		}
	default:
		return false, fmt.Errorf("%s must be 1 or 0, got %q", repoReviewEnv, v)
	}
	if len(envList(adminsEnv)) == 0 {
		return false, errors.New("repository review is on but " + adminsEnv + " is empty: no one could approve a repository; set " +
			adminsEnv + "=<login> or " + repoReviewEnv + "=0")
	}
	return true, nil
}

// logRegistration logs, once at start, who may register what: how many workspaces one login may
// create and whether a new repository waits for review.
func logRegistration(logger zerolog.Logger, perUser int, review bool) {
	logger.Info().Int("workspaces_per_user", perUser).Bool("repo_review", review).Strs("admins", envList(adminsEnv)).
		Msg("registration: workspaces one login may create (0: only a listed CardOut admin), and whether a new repository waits for review")
}

// Request rate limits per minute, read from the environment or .env; 0 turns one off.
const (
	rateTokenEnv     = "CARDOUT_RATE_LIMIT_TOKEN"
	rateWorkspaceEnv = "CARDOUT_RATE_LIMIT_WORKSPACE"
	rateIPEnv        = "CARDOUT_RATE_LIMIT_IP"
)

// rateLimits reads the request rate limits, each ops.DefaultRateLimits' when unset.
func rateLimits() (ops.RateLimits, error) {
	l := ops.DefaultRateLimits
	for _, f := range []struct {
		env string
		dst *int
	}{{rateTokenEnv, &l.Token}, {rateWorkspaceEnv, &l.Workspace}, {rateIPEnv, &l.IP}} {
		v := strings.TrimSpace(os.Getenv(f.env))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return l, fmt.Errorf("%s=%q is not a whole number of 0 or more", f.env, v)
		}
		*f.dst = n
	}
	return l, nil
}
