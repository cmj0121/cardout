package reqctx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"github.com/cmj0121/cardout/internal/core"
)

// newContext is a gin context of one request with body, and the recorder it answers into.
func newContext(method, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.ReleaseMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/v1/things", strings.NewReader(body))
	return c, rec
}

// errorOf decodes the JSON error rec answered.
func errorOf(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return body.Error.Code, body.Error.Message
}

func TestRequestIDAndLog(t *testing.T) {
	var buf bytes.Buffer
	fallback := zerolog.Nop()
	if id := ID(context.Background()); id != "" {
		t.Errorf("ID outside a request = %q, want none", id)
	}
	if got := Log(context.Background(), &fallback); got != &fallback {
		t.Errorf("Log outside a request = %p, want the fallback %p", got, &fallback)
	}
	ctx := WithID(context.Background(), "req-1", zerolog.New(&buf))
	if id := ID(ctx); id != "req-1" {
		t.Errorf("ID = %q, want req-1", id)
	}
	Log(ctx, &fallback).Info().Msg("hello")
	var line struct {
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil || line.Message != "hello" || line.RequestID != "req-1" {
		t.Errorf("log = %q (%v), want hello with request_id req-1", buf.String(), err)
	}
}

func TestIdentity(t *testing.T) {
	c, _ := newContext(http.MethodGet, "")
	if Authenticated(c) || Actor(c) != LocalActor || Cred(c) != "" {
		t.Errorf("no gate: authenticated %v, actor %+v, cred %q; want the local actor alone", Authenticated(c), Actor(c), Cred(c))
	}
	if who, ok := CallerOf(c); ok || who != (Caller{}) {
		t.Errorf("no gate: caller = %+v, %v; want none", who, ok)
	}

	by := core.Actor{Kind: "human", Name: "octocat"}
	who := Caller{ID: 583231, Login: "octocat", Owner: true}
	Authenticate(c, by, who, CredBearer)
	if !Authenticated(c) || Actor(c) != by || Cred(c) != CredBearer {
		t.Errorf("after the gate: authenticated %v, actor %+v, cred %q", Authenticated(c), Actor(c), Cred(c))
	}
	if got, ok := CallerOf(c); !ok || got != who {
		t.Errorf("caller = %+v, %v; want %+v", got, ok, who)
	}
	SetCaller(c, Caller{Login: "hubot"})
	if got, ok := CallerOf(c); !ok || got.Login != "hubot" || got.Owner {
		t.Errorf("caller after SetCaller = %+v, %v; want hubot", got, ok)
	}
}

func TestBoardSession(t *testing.T) {
	for _, tt := range []struct {
		name, cred, origin string
		want               bool
	}{
		{"session cookie", CredSession, "", true},
		{"static bearer", CredBearer, "http://127.0.0.1:8080", false},
		{"agent token", CredAgent, "http://127.0.0.1:8080", false},
		{"local browser", "", "http://127.0.0.1:8080", true},
		{"local script", "", "", false},
	} {
		c, _ := newContext(http.MethodPost, "")
		if tt.cred != "" {
			Authenticate(c, LocalActor, Caller{}, tt.cred)
		}
		if tt.origin != "" {
			c.Request.Header.Set("Origin", tt.origin)
		}
		if got := BoardSession(c); got != tt.want {
			t.Errorf("%s: BoardSession = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestToken(t *testing.T) {
	if got := TokenOf(context.Background()); got != nil {
		t.Errorf("TokenOf without a token = %+v, want nil", got)
	}
	tok := &core.TokenAuth{}
	if got := TokenOf(WithToken(context.Background(), tok)); got != tok {
		t.Errorf("TokenOf = %p, want %p", got, tok)
	}
}

func TestFail(t *testing.T) {
	domain := func(code core.Code) error { return &core.Error{Code: code, Message: "why"} }
	for _, tt := range []struct {
		name          string
		err           error
		status        int
		code, message string
		logged        bool
	}{
		{"invalid", Invalid("bad field"), http.StatusBadRequest, "invalid", "bad field", false},
		{"cross repo", domain(core.CrossRepo), http.StatusBadRequest, string(core.CrossRepo), "why", false},
		{"not found", domain(core.NotFound), http.StatusNotFound, string(core.NotFound), "why", false},
		{"forbidden", domain(core.Forbidden), http.StatusConflict, string(core.Forbidden), "why", false},
		{"conflict", domain(core.Conflict), http.StatusConflict, string(core.Conflict), "why", false},
		{"busy", domain(core.Busy), http.StatusServiceUnavailable, string(core.Busy), "why", false},
		{"quota", domain(core.Quota), http.StatusConflict, string(core.Quota), "why", false},
		{"read only", domain(core.ReadOnly), http.StatusLocked, string(core.ReadOnly), "why", false},
		{"not approved", domain(core.NotApproved), http.StatusLocked, "not_approved", "why", false},
		{"wrapped", errors.Join(errors.New("ctx"), domain(core.NotFound)), http.StatusNotFound, string(core.NotFound), "why", false},
		{"unavailable", &UnavailableError{Msg: "github is down"}, http.StatusBadGateway, "unavailable", "github is down", false},
		{"unknown code", domain(core.Code("mystery")), http.StatusInternalServerError, "internal", "internal error", true},
		{"plain error", errors.New("disk on fire"), http.StatusInternalServerError, "internal", "internal error", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := zerolog.New(&buf)
			c, rec := newContext(http.MethodPost, "")
			Fail(c, &logger, tt.err)
			code, message := errorOf(t, rec)
			if rec.Code != tt.status || code != tt.code || message != tt.message || !c.IsAborted() {
				t.Errorf("Fail = %d %s %q (aborted %v), want %d %s %q", rec.Code, code, message, c.IsAborted(), tt.status, tt.code, tt.message)
			}
			if logged := strings.Contains(buf.String(), `"message":"request failed"`); logged != tt.logged {
				t.Errorf("logged = %v (%s), want %v", logged, buf.String(), tt.logged)
			}
			if tt.logged && (!strings.Contains(buf.String(), `"path":"/api/v1/things"`) || !strings.Contains(buf.String(), `"method":"POST"`)) {
				t.Errorf("log %s lacks the request's method and path", buf.String())
			}
			if strings.Contains(rec.Body.String(), "disk on fire") {
				t.Errorf("the answer shows the hidden error: %s", rec.Body)
			}
		})
	}
	if msg := (&UnavailableError{Msg: "github is down"}).Error(); msg != "github is down" {
		t.Errorf("UnavailableError = %q", msg)
	}
}

func TestRedirect(t *testing.T) {
	c, _ := newContext(http.MethodGet, "")
	Redirect(c, "/w/default")
	if c.Writer.Status() != http.StatusFound || c.Writer.Header().Get("Location") != "/w/default" {
		t.Errorf("Redirect = %d %q, want 302 /w/default", c.Writer.Status(), c.Writer.Header().Get("Location"))
	}
}

// invalidMessage is the message of err, which must be an invalid domain error.
func invalidMessage(t *testing.T, err error) string {
	t.Helper()
	var e *core.Error
	if !errors.As(err, &e) || e.Code != core.Invalid {
		t.Fatalf("err = %v, want an invalid domain error", err)
	}
	return e.Message
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestReadBody(t *testing.T) {
	c, _ := newContext(http.MethodPost, `{"a":1}`)
	if b, err := ReadBody(c); err != nil || string(b) != `{"a":1}` {
		t.Errorf("ReadBody = %q, %v", b, err)
	}
	c, _ = newContext(http.MethodPost, strings.Repeat("x", maxBody+1))
	_, err := ReadBody(c)
	if msg := invalidMessage(t, err); msg != "request body too large" {
		t.Errorf("past the limit: %q", msg)
	}
	c, _ = newContext(http.MethodPost, "")
	c.Request = httptest.NewRequest(http.MethodPost, "/", failingBody{})
	if _, err := ReadBody(c); err == nil || err.Error() != "connection reset" {
		t.Errorf("a failing body = %v, want its own error", err)
	}
}

func TestDecodeObject(t *testing.T) {
	c, _ := newContext(http.MethodPost, `{"a":1,"b":"x"}`)
	fields, err := DecodeObject(c)
	if err != nil || len(fields) != 2 || string(fields["a"]) != "1" || string(fields["b"]) != `"x"` {
		t.Errorf("DecodeObject = %v, %v", fields, err)
	}
	for body, want := range map[string]string{
		``:           "invalid request body: expected a JSON object",
		`null`:       "invalid request body: expected a JSON object",
		`[1]`:        "invalid request body: expected a JSON object",
		`{"a":`:      "invalid request body: expected a JSON object",
		`{"a":1} {}`: "invalid request body: trailing data",
	} {
		c, _ := newContext(http.MethodPost, body)
		_, err := DecodeObject(c)
		if msg := invalidMessage(t, err); msg != want {
			t.Errorf("DecodeObject(%q) = %q, want %q", body, msg, want)
		}
	}
	c, _ = newContext(http.MethodPost, strings.Repeat(" ", maxBody+1))
	_, err = DecodeObject(c)
	if msg := invalidMessage(t, err); msg != "request body too large" {
		t.Errorf("past the limit: %q", msg)
	}
}

func TestBind(t *testing.T) {
	type thing struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	c, _ := newContext(http.MethodPost, `{"name":"a","count":2}`)
	var got thing
	if err := Bind(c, &got); err != nil || got != (thing{Name: "a", Count: 2}) {
		t.Errorf("Bind = %+v, %v", got, err)
	}
	for body, want := range map[string]string{
		`{"name":"a","extra":1}`: "unknown field extra",
		`{"Name":"a"}`:           "unknown field Name",
		`[]`:                     "invalid request body: expected a JSON object",
	} {
		c, _ := newContext(http.MethodPost, body)
		if msg := invalidMessage(t, Bind(c, &thing{})); msg != want {
			t.Errorf("Bind(%q) = %q, want %q", body, msg, want)
		}
	}
	c, _ = newContext(http.MethodPost, `{"count":"two"}`)
	if msg := invalidMessage(t, Bind(c, &thing{})); !strings.HasPrefix(msg, "invalid count: ") {
		t.Errorf("a mistyped field = %q, want it named", msg)
	}
}
