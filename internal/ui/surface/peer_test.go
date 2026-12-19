package surface

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"testing"
)

func TestPublicHosts(t *testing.T) {
	for in, want := range map[string][]string{
		"https://Cards.Example.com":     {"cards.example.com", "cards.example.com:443"},
		"https://cards.example.com:443": {"cards.example.com:443", "cards.example.com"},
		"http://cards.example.com":      {"cards.example.com", "cards.example.com:80"},
		"http://cards.example.com:80":   {"cards.example.com:80", "cards.example.com"},
		"http://cards.example.com:8443": {"cards.example.com:8443"},
		"https://[2001:db8::1]:8443":    {"[2001:db8::1]:8443"},
	} {
		u, err := url.Parse(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := PublicHosts(u); !slices.Equal(got, want) {
			t.Errorf("PublicHosts(%s) = %v, want %v", in, got, want)
		}
	}
}

func TestPublicHostSet(t *testing.T) {
	if set, err := PublicHostSet(""); err != nil || set == nil || len(set) != 0 {
		t.Errorf("no public URL = %v, %v; want an empty set", set, err)
	}
	set, err := PublicHostSet("https://cards.example.com")
	if err != nil || len(set) != 2 || !set["cards.example.com"] || !set["cards.example.com:443"] {
		t.Errorf("PublicHostSet = %v, %v", set, err)
	}
	if set, err := PublicHostSet("://"); err == nil || set != nil {
		t.Errorf("a malformed URL = %v, %v; want an error", set, err)
	}
}

func TestLocalRequest(t *testing.T) {
	public, err := PublicHostSet("https://cards.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, remote, host, header string
		public                     map[string]bool
		want                       bool
	}{
		{"loopback, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "", nil, true},
		{"ipv6 loopback", "[::1]:5000", "localhost:8080", "", nil, true},
		{"another loopback address", "127.0.0.2:5000", "127.0.0.1:8080", "", nil, true},
		{"X-Forwarded-For, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-For", nil, false},
		{"X-Forwarded-Host, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-Host", nil, false},
		{"X-Forwarded-Proto, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-Proto", nil, false},
		{"Forwarded, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "Forwarded", nil, false},
		{"X-Real-IP, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "X-Real-IP", nil, false},
		{"another header, local mode", "127.0.0.1:5000", "127.0.0.1:8080", "X-Request-Id", nil, true},
		{"forwarded with an empty host set", "127.0.0.1:5000", "localhost:8080", "X-Forwarded-For", map[string]bool{}, false},
		{"remote peer", "203.0.113.9:4321", "127.0.0.1:8080", "", nil, false},
		{"no port", "127.0.0.1", "127.0.0.1:8080", "", nil, false},
		{"a name, not an address", "localhost:1234", "127.0.0.1:8080", "", nil, false},
		{"no peer", "", "127.0.0.1:8080", "", nil, false},
		{"loopback, public mode", "127.0.0.1:5000", "127.0.0.1:8080", "", public, true},
		{"for the public host", "127.0.0.1:5000", "cards.example.com", "", public, false},
		{"for the public host, another case", "127.0.0.1:5000", "CARDS.example.com:443", "", public, false},
		{"X-Forwarded-For", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-For", public, false},
		{"X-Forwarded-Host", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-Host", public, false},
		{"X-Forwarded-Proto", "127.0.0.1:5000", "127.0.0.1:8080", "X-Forwarded-Proto", public, false},
		{"Forwarded", "127.0.0.1:5000", "127.0.0.1:8080", "Forwarded", public, false},
		{"X-Real-IP", "127.0.0.1:5000", "127.0.0.1:8080", "X-Real-IP", public, false},
		{"another header", "127.0.0.1:5000", "127.0.0.1:8080", "X-Request-Id", public, true},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr, r.Host = tt.remote, tt.host
		if tt.header != "" {
			r.Header.Set(tt.header, "127.0.0.1")
		}
		if got := LocalRequest(r, tt.public, true); got != tt.want {
			t.Errorf("%s: LocalRequest = %v, want %v", tt.name, got, tt.want)
		}
		if LocalRequest(r, tt.public, false) {
			t.Errorf("%s: LocalRequest without trust = true, want false", tt.name)
		}
	}
}

func TestPeerIn(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32")}
	for remote, want := range map[string]bool{
		"10.0.0.5:4000":          true,
		"[::ffff:10.0.0.5]:4000": true,
		"[2001:db8::7]:4000":     true,
		"203.0.113.9:4321":       false,
		"[2001:db9::7]:4000":     false,
		"10.0.0.5":               false,
		"garbage":                false,
		"":                       false,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if got := PeerIn(r, proxies); got != want {
			t.Errorf("PeerIn(%q) = %v, want %v", remote, got, want)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.5:4000"
	if PeerIn(r, nil) {
		t.Error("a peer is in no proxies")
	}
}
