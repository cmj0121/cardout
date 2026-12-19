// Where a request comes from: its TCP peer, the public URL's hosts and the trusted proxies.

package surface

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// PublicHosts returns the lowercased Host forms of u: its host, with and
// without the scheme's default port when it uses that port.
func PublicHosts(u *url.URL) []string {
	host := strings.ToLower(u.Host)
	def := map[string]string{"http": "80", "https": "443"}[u.Scheme]
	switch u.Port() {
	case def:
		return []string{host, strings.TrimSuffix(host, ":"+def)}
	case "":
		return []string{host, host + ":" + def}
	}
	return []string{host}
}

// PublicHostSet is the set of publicURL's hosts, empty for none.
func PublicHostSet(publicURL string) (map[string]bool, error) {
	public := map[string]bool{}
	if publicURL == "" {
		return public, nil
	}
	u, err := url.Parse(publicURL)
	if err != nil {
		return nil, err
	}
	for _, h := range PublicHosts(u) {
		public[h] = true
	}
	return public, nil
}

// LocalRequest reports whether r is local by the remote gate's rule: a loopback peer, not for a
// public host and without a forwarding header, whether or not a public URL is set (a same-host
// proxy makes every peer loopback). public is PublicHostSet's. A same-host proxy that adds no
// forwarding header, with no public URL set or with a Host it rewrote to a loopback one, cannot
// be told apart from this host's own browser and is local; trust false closes that: no request
// is local then.
func LocalRequest(r *http.Request, public map[string]bool, trust bool) bool {
	return trust && isLoopbackPeer(r.RemoteAddr) && !public[strings.ToLower(r.Host)] && !forwarded(r)
}

// forwarded reports whether r carries any forwarding header; values are never trusted.
func forwarded(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-Ip"} {
		if _, ok := r.Header[h]; ok {
			return true
		}
	}
	return false
}

func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// PeerIn reports whether r's TCP peer is in one of proxies.
func PeerIn(r *http.Request, proxies []netip.Prefix) bool {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap()
	for _, p := range proxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}
