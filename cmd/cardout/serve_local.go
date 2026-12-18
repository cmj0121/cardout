// The loopback owner serve reads from the environment: whether a loopback request is the owner without signing in.

package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/rs/zerolog"
)

// localOwnerEnv says whether, outside service mode, a loopback request is the owner without
// signing in: 1 or 0; unset, it is only while the public URL is absent or itself loopback.
const localOwnerEnv = "CARDOUT_LOCAL_OWNER"

// localOwner reads localOwnerEnv for publicURL (ParsePublicURL's, empty for none). A same-host
// proxy in front of a public URL makes every peer loopback, so unset trusts loopback only when
// no such proxy is expected. Service mode, which signs every request in, ignores a valid setting
// with a warning.
func localOwner(logger zerolog.Logger, service bool, publicURL string) (bool, error) {
	v := os.Getenv(localOwnerEnv)
	if v != "" && v != "1" && v != "0" {
		return false, fmt.Errorf("%s must be 1 or 0, got %q", localOwnerEnv, v)
	}
	if service {
		if v != "" {
			logger.Warn().Msg(localOwnerEnv + " is ignored: service mode has no loopback owner")
		}
		return false, nil
	}
	loopback := loopbackURL(publicURL)
	switch {
	case !loopback && v != "1":
		logger.Warn().Msg("loopback requests are not the owner: the public URL is not loopback; set " + localOwnerEnv +
			"=1 to trust this host's loopback, or run service mode with GitHub sign-in")
		return false, nil
	case v == "0":
		logger.Warn().Msg("loopback requests are not the owner: " + localOwnerEnv +
			" is 0; unset it to trust this host's loopback, or run service mode with GitHub sign-in")
		return false, nil
	}
	return true, nil
}

// loopbackURL reports whether publicURL is empty or names this host's loopback: localhost, a
// name under .localhost or a loopback address.
func loopbackURL(publicURL string) bool {
	if publicURL == "" {
		return true
	}
	u, err := url.Parse(publicURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	ip := net.ParseIP(h)
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || ip != nil && ip.IsLoopback()
}
