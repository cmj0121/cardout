package server_test

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/app/apptest"
	"github.com/cmj0121/cardout/internal/ui/auth"
	"github.com/cmj0121/cardout/internal/ui/ops"
	"github.com/cmj0121/cardout/internal/ui/server"
	"github.com/cmj0121/cardout/internal/ui/server/uitest"
	"github.com/cmj0121/cardout/internal/ui/surface"
)

func TestGuard(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"localhost host", map[string]string{"Host": "localhost:8080"}, http.StatusOK},
		{"ipv6 host", map[string]string{"Host": "[::1]:8080"}, http.StatusOK},
		{"same origin", map[string]string{"Origin": "http://127.0.0.1:8080"}, http.StatusOK},
		{"bad host", map[string]string{"Host": "evil.com"}, http.StatusForbidden},
		{"wrong port", map[string]string{"Host": "127.0.0.1:9090"}, http.StatusForbidden},
		{"foreign origin", map[string]string{"Origin": "http://evil.com"}, http.StatusForbidden},
		{"https origin", map[string]string{"Origin": "https://127.0.0.1:8080"}, http.StatusForbidden},
		{"null origin", map[string]string{"Origin": "null"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rec := serve(t, "/api/version", tt.headers); rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestGuardListenerAddress(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	tests := []struct {
		name, listen, host, origin string
		want                       int
	}{
		{"own loopback ip", "127.0.0.2:8080", "127.0.0.2:8080", "", http.StatusOK},
		{"own loopback ip origin", "127.0.0.2:8080", "127.0.0.2:8080", "http://127.0.0.2:8080", http.StatusOK},
		{"default hosts still allowed", "127.0.0.2:8080", "localhost:8080", "", http.StatusOK},
		{"other loopback ip", "127.0.0.2:8080", "127.0.0.3:8080", "", http.StatusForbidden},
		{"bare host on port 80", "127.0.0.1:80", "localhost", "", http.StatusOK},
		{"bare own ip on port 80", "127.0.0.2:80", "127.0.0.2", "http://127.0.0.2", http.StatusOK},
		{"bare ipv6 on port 80", "[::1]:80", "[::1]", "http://[::1]", http.StatusOK},
		{"bare host on other port", "127.0.0.1:8080", "localhost", "", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			newGuard(t, ok, tt.listen).ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestValidateListen(t *testing.T) {
	tests := []struct {
		listen string
		ok     bool
	}{
		{"127.0.0.1:0", true},
		{"[::1]:0", true},
		{"localhost:0", true},
		{":8080", false},
		{"0.0.0.0:8080", false},
		{"[::]:8080", false},
		{"example.com:8080", false},
	}
	for _, tt := range tests {
		t.Run(tt.listen, func(t *testing.T) {
			err := server.ValidateListen(tt.listen, false)
			if (err == nil) != tt.ok {
				t.Errorf("validateListen(%q) err = %v, want ok=%v", tt.listen, err, tt.ok)
			}
		})
	}
}

func TestValidateListenPublic(t *testing.T) {
	for _, listen := range []string{"0.0.0.0:80", ":8080", "[::]:8080", "127.0.0.1:0"} {
		if err := server.ValidateListen(listen, true); err != nil {
			t.Errorf("validateListen(%q, public) = %v, want nil", listen, err)
		}
	}
	if err := server.ValidateListen("0.0.0.0", true); err == nil {
		t.Error("validateListen without port in public mode = nil, want error")
	}
}

func TestGuardPublicURL(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	tests := []struct {
		name, public, listen, host, origin string
		want                               int
	}{
		{"public host", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "", http.StatusOK},
		{"public origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"mixed case public url", "https://Cards.Example.com", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"default port bare host", "https://cards.example.com:443", "0.0.0.0:8080", "cards.example.com", "https://cards.example.com", http.StatusOK},
		{"default port with port", "https://cards.example.com:443", "0.0.0.0:8080", "cards.example.com:443", "https://cards.example.com:443", http.StatusOK},
		{"explicit port", "http://cards.example.com:8443", "0.0.0.0:8080", "cards.example.com:8443", "http://cards.example.com:8443", http.StatusOK},
		{"explicit port bare host", "http://cards.example.com:8443", "0.0.0.0:8080", "cards.example.com", "", http.StatusForbidden},
		{"loopback still allowed", "https://cards.example.com", "0.0.0.0:8080", "127.0.0.1:8080", "http://127.0.0.1:8080", http.StatusOK},
		{"unspecified listen ip", "https://cards.example.com", "0.0.0.0:8080", "0.0.0.0:8080", "", http.StatusForbidden},
		{"public origin wrong scheme", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "http://cards.example.com", http.StatusForbidden},
		{"foreign origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://evil.com", http.StatusForbidden},
		{"foreign host", "https://cards.example.com", "0.0.0.0:8080", "evil.com", "", http.StatusForbidden},
		{"https loopback origin", "https://cards.example.com", "0.0.0.0:8080", "cards.example.com", "https://127.0.0.1:8080", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, err := server.HostGuard(ok, tt.listen, tt.public, zerolog.Nop())
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Host = tt.host
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestRemoteGate(t *testing.T) {
	board := publicBoard(t)
	var buf bytes.Buffer
	h, err := server.RemoteGate(board, "https://cards.example.com", false, true, zerolog.New(&buf))
	if err != nil {
		t.Fatal(err)
	}
	host := "127.0.0.1:8080"
	do := func(method, path, remote string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = host
		req.RemoteAddr = remote
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	const remote = "203.0.113.9:4321"

	for path, typ := range map[string]string{"/robots.txt": textType, "/sitemap.xml": xmlType, "/sitemap.txt": textType, "/w/default/r/" + apptest.RepoB: htmlType} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if rec := do(method, path, remote, nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != typ {
				t.Errorf("remote %s %s = %d %q, want 200 %q", method, path, rec.Code, rec.Header().Get("Content-Type"), typ)
			}
		}
	}
	for _, path := range []string{"/r/" + apptest.RepoB, "/r/" + strings.ToLower(apptest.RepoB), "/w/default/r/" + strings.ToLower(apptest.RepoB)} {
		if rec := do(http.MethodGet, path, remote, nil); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/w/default/r/"+apptest.RepoB {
			t.Errorf("remote GET %s = %d %q, want 301", path, rec.Code, rec.Header().Get("Location"))
		}
	}

	buf.Reset()
	blocked := []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/index.html"},
		{http.MethodGet, "/api/v1/repos"},
		{http.MethodGet, "/api/version"},
		{http.MethodPost, "/mcp"},
		{http.MethodGet, "/mcp"},
		{http.MethodGet, "/skill/"},
		{http.MethodPost, "/robots.txt"},
		{http.MethodPut, "/sitemap.xml"},
		{http.MethodGet, "/r/"},
		{http.MethodGet, "/r/" + apptest.RepoB + "/x"},
		{http.MethodGet, "/r/.."},
		{http.MethodGet, "/w/default"},
		{http.MethodGet, "/w/default/r/"},
		{http.MethodGet, "/w//r/" + apptest.RepoB},
		{http.MethodGet, "/w/../r/" + apptest.RepoB},
		{http.MethodGet, "/w/default/r/" + apptest.RepoB + "/x"},
		{http.MethodGet, "/w/a/b/r/" + apptest.RepoB},
		{http.MethodPost, "/w/default/r/" + apptest.RepoB},
		{http.MethodGet, "/robots.txt/"},
		{http.MethodGet, "/ROBOTS.TXT"},
	}
	for _, b := range blocked {
		rec := do(b.method, b.path, remote, nil)
		if rec.Code != http.StatusNotFound || rec.Body.String() != "not found\n" {
			t.Errorf("remote %s %s = %d %q, want gate 404", b.method, b.path, rec.Code, rec.Body.String())
		}
	}
	if lines := uitest.LogLines(t, &buf); len(lines) != len(blocked) || lines[0].Level != "debug" || lines[0].Status != http.StatusNotFound || lines[0].Remote != remote {
		t.Errorf("logs = %+v, want one debug per blocked request", lines)
	}

	spoof := map[string]string{"X-Forwarded-For": "127.0.0.1", "X-Real-IP": "127.0.0.1", "Forwarded": "for=127.0.0.1"}
	if rec := do(http.MethodGet, "/api/v1/repos", remote, spoof); rec.Code != http.StatusNotFound {
		t.Errorf("remote with forwarding headers = %d, want 404", rec.Code)
	}
	for _, addr := range []string{"", "garbage", "127.0.0.1", "localhost:1234"} {
		if rec := do(http.MethodGet, "/api/v1/repos", addr, nil); rec.Code != http.StatusNotFound {
			t.Errorf("RemoteAddr %q = %d, want 404", addr, rec.Code)
		}
	}

	for _, addr := range []string{"127.0.0.1:5555", "[::1]:5555", "127.0.0.2:5555"} {
		for _, path := range []string{"/", "/api/v1/repos", "/skill/"} {
			if rec := do(http.MethodGet, path, addr, nil); rec.Code != http.StatusOK {
				t.Errorf("loopback %s GET %s = %d, want 200", addr, path, rec.Code)
			}
		}
	}
	if rec := do(http.MethodPost, "/api/v1/repos", "127.0.0.1:5555", nil); rec.Code == http.StatusNotFound && rec.Body.String() == "not found\n" {
		t.Errorf("loopback POST /api/v1/repos hit the gate")
	}

	// A same-host proxy makes every peer loopback: the public Host is gated too.
	for _, host = range []string{"cards.example.com", "CARDS.example.com", "cards.example.com:443"} {
		for _, path := range []string{"/robots.txt", "/sitemap.xml", "/sitemap.txt", "/w/default/r/" + apptest.RepoB} {
			if rec := do(http.MethodGet, path, "127.0.0.1:5555", nil); rec.Code != http.StatusOK {
				t.Errorf("loopback peer Host %s GET %s = %d, want 200", host, path, rec.Code)
			}
		}
		for _, b := range []struct{ method, path string }{
			{http.MethodGet, "/"}, {http.MethodGet, "/api/v1/repos"}, {http.MethodPost, "/api/v1/repos"},
			{http.MethodPost, "/mcp"}, {http.MethodGet, "/mcp"}, {http.MethodGet, "/skill/"},
		} {
			if rec := do(b.method, b.path, "127.0.0.1:5555", nil); rec.Code != http.StatusNotFound || rec.Body.String() != "not found\n" {
				t.Errorf("loopback peer Host %s %s %s = %d %q, want gate 404", host, b.method, b.path, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestRemoteGateForwarded(t *testing.T) {
	board := publicBoard(t)
	headers := []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-IP"}
	blocked := []struct{ method, path string }{
		{http.MethodGet, "/"}, {http.MethodGet, "/api/v1/repos"}, {http.MethodPost, "/api/v1/repos"},
		{http.MethodPost, "/mcp"}, {http.MethodGet, "/mcp"},
	}
	seo := []string{"/robots.txt", "/sitemap.xml", "/sitemap.txt", "/w/default/r/" + apptest.RepoB}
	for _, publicURL := range []string{"https://cards.example.com", ""} {
		h, err := server.RemoteGate(board, publicURL, false, true, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		do := func(method, path, header string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1:8080"
			req.RemoteAddr = "127.0.0.1:5555"
			if header != "" {
				req.Header[http.CanonicalHeaderKey(header)] = []string{""}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		gated := func(rec *httptest.ResponseRecorder) bool {
			return rec.Code == http.StatusNotFound && rec.Body.String() == "not found\n"
		}
		for _, header := range headers {
			for _, b := range blocked {
				if rec := do(b.method, b.path, header); !gated(rec) {
					t.Errorf("public %q %s %s with %s = %d %q, want gate 404", publicURL, b.method, b.path, header, rec.Code, rec.Body.String())
				}
			}
			for _, path := range seo {
				if rec := do(http.MethodGet, path, header); rec.Code != http.StatusOK {
					t.Errorf("public %q GET %s with %s = %d, want 200", publicURL, path, header, rec.Code)
				}
			}
		}
		for _, b := range blocked {
			if rec := do(b.method, b.path, ""); gated(rec) {
				t.Errorf("public %q %s %s without forwarding header hit the gate", publicURL, b.method, b.path)
			}
		}
	}
}

func TestRemoteGateWriteDeadline(t *testing.T) {
	old := *server.GateWriteTimeout
	*server.GateWriteTimeout = 50 * time.Millisecond
	t.Cleanup(func() { *server.GateWriteTimeout = old })
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		io.WriteString(w, "late")
	})
	h, err := server.RemoteGate(slow, "https://cards.example.com", false, true, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	get := func(host string) (string, error) {
		req, err := http.NewRequest(http.MethodGet, srv.URL+"/robots.txt", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return string(b), err
	}
	if body, err := get("cards.example.com"); err == nil {
		t.Errorf("public Host slow response = %q, want write deadline error", body)
	}
	if body, err := get("127.0.0.1"); err != nil || body != "late" {
		t.Errorf("loopback Host slow response = %q, %v, want no deadline", body, err)
	}
}

func TestSecurityHeaders(t *testing.T) {
	want := map[string]string{
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'self'; img-src 'self' https://avatars.githubusercontent.com; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self'; require-trusted-types-for 'script'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
	}
	tests := []struct {
		name, path string
		headers    map[string]string
		code       int
	}{
		{"index", "/", nil, http.StatusOK},
		{"static", "/app.js", nil, http.StatusOK},
		{"api", "/api/version", nil, http.StatusOK},
		{"api 404", "/api/x", nil, http.StatusNotFound},
		{"static 404", "/nope.txt", nil, http.StatusNotFound},
		{"guard 403", "/", map[string]string{"Host": "evil.com"}, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := serve(t, tt.path, tt.headers)
			if rec.Code != tt.code {
				t.Fatalf("status = %d, want %d", rec.Code, tt.code)
			}
			for k, v := range want {
				if got := rec.Header().Get(k); got != v {
					t.Errorf("%s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestCheckLoopback(t *testing.T) {
	tests := []struct {
		addr net.Addr
		ok   bool
	}{
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}, true},
		{&net.TCPAddr{IP: net.ParseIP("::1"), Port: 8080}, true},
		{&net.TCPAddr{IP: net.ParseIP("192.168.1.10"), Port: 8080}, false},
		{&net.TCPAddr{IP: net.IPv4zero, Port: 8080}, false},
		{&net.UnixAddr{Name: "/tmp/x", Net: "unix"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.addr.String(), func(t *testing.T) {
			if err := server.CheckLoopback(tt.addr); (err == nil) != tt.ok {
				t.Errorf("checkLoopback(%v) err = %v, want ok=%v", tt.addr, err, tt.ok)
			}
		})
	}
}

func TestGuardRejectionLog(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	serveWith(t, logger, http.NotFoundHandler(), "/", map[string]string{"Host": "evil.com", "Origin": "http://evil.com"})
	lines := uitest.LogLines(t, &buf)
	if len(lines) != 1 || lines[0].Level != "warn" || lines[0].Host != "evil.com" ||
		lines[0].Origin != "http://evil.com" || lines[0].Status != http.StatusForbidden {
		t.Errorf("logs = %+v, want one warn with host and origin", lines)
	}
}

const hookSecret = "whsec_test"

// TestWebhookThroughTheGates: GitHub reaches the webhook without a credential in service mode
// and, with the App set, from a remote peer in public mode; without the App it stays closed.
func TestWebhookThroughTheGates(t *testing.T) {
	post := func(h http.Handler, host, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, surface.Webhook, strings.NewReader(`{}`))
		req.Host, req.RemoteAddr = host, remote
		req.Header.Set("X-GitHub-Event", "ping")
		req.Header.Set("X-GitHub-Delivery", "g-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	signatureRefused := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusUnauthorized && strings.Contains(rec.Body.String(), "signature")
	}

	// GitHub's deliveries come without a credential: the per-address cap does not count them
	svc := uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), server.WithGitHubApp(&apptest.App{}, hookSecret), server.WithPublicURL(uitest.SvcPublic),
		server.WithService(auth.ServiceConfig{Token: uitest.SvcToken, Owner: uitest.SvcOwner}), server.WithRateLimits(ops.RateLimits{IP: 1}))
	for i := range 3 {
		if rec := post(server.ServiceGate(svc), uitest.SvcHost, "203.0.113.9:4000"); !signatureRefused(rec) {
			t.Fatalf("service mode, delivery %d = %d %s; want the webhook's own signature check", i, rec.Code, rec.Body)
		}
	}

	const public = "https://cards.example.com"
	for _, app := range []bool{true, false} {
		opts := []server.Option{server.WithPublicURL(public)}
		if app {
			opts = append(opts, server.WithGitHubApp(&apptest.App{}, hookSecret))
		}
		h, err := server.RemoteGate(uitest.NewServer(zerolog.Nop(), apptest.OpenStore(t), opts...), public, app, true, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		rec := post(h, "cards.example.com", "203.0.113.9:4000")
		if app && !signatureRefused(rec) || !app && rec.Code != http.StatusNotFound {
			t.Fatalf("public mode, app %v = %d %s", app, rec.Code, rec.Body)
		}
	}
}

// TestRemoteGateLocalOwner: with the loopback owner off, a loopback request a same-host proxy
// sent with a rewritten Host and no forwarding header gets the gate's plain 404 on the board, the
// API, MCP and metrics, and still reads the SEO surface; with it on, it stays the owner.
func TestRemoteGateLocalOwner(t *testing.T) {
	board := publicBoard(t)
	owner := []struct{ method, path string }{
		{http.MethodGet, "/"}, {http.MethodGet, "/api/v1/repos"}, {http.MethodPost, "/mcp"}, {http.MethodGet, "/metrics"},
	}
	for _, tc := range []struct {
		publicURL string
		trust     bool
	}{
		{"https://cards.example.com", false},
		{"https://cards.example.com", true},
		{"http://localhost:8080", false},
		{"", false},
		{"", true},
	} {
		h, err := server.Handler(board, "127.0.0.1:8080", zerolog.Nop(), server.WithPublicURL(tc.publicURL), server.WithLocalOwner(tc.trust))
		if err != nil {
			t.Fatal(err)
		}
		do := func(method, path string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, nil)
			req.Host = "127.0.0.1:8080"
			req.RemoteAddr = "127.0.0.1:5555"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		for _, o := range owner {
			rec := do(o.method, o.path)
			if gated := rec.Code == http.StatusNotFound && rec.Body.String() == "not found\n"; gated == tc.trust {
				t.Errorf("public %q trust %v: %s %s = %d %q, gated want %v", tc.publicURL, tc.trust, o.method, o.path, rec.Code, rec.Body.String(), !tc.trust)
			}
		}
		if rec := do(http.MethodGet, "/robots.txt"); rec.Code != http.StatusOK {
			t.Errorf("public %q trust %v: GET /robots.txt = %d, want 200", tc.publicURL, tc.trust, rec.Code)
		}
	}
}

// TestLocalOwnerDefault: without WithLocalOwner a loopback request is the owner, as before.
func TestLocalOwnerDefault(t *testing.T) {
	h, err := server.Handler(publicBoard(t), "127.0.0.1:8080", zerolog.Nop(), server.WithPublicURL("https://cards.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	req.Host = "127.0.0.1:8080"
	req.RemoteAddr = "127.0.0.1:5555"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /api/v1/repos = %d %q, want 200", rec.Code, rec.Body.String())
	}
}
