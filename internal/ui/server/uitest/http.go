// The requests the tests send a handler, and what they check of its answers.

package uitest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/ui/auth"
)

// Req is one request to a handler; the zero value is a GET without a body.
type Req struct {
	Method, Path, Body   string
	Host, Origin, Remote string // "" keeps httptest's
	Cookies              []*http.Cookie
	Header               map[string]string
	Ctx                  context.Context
}

// Do serves r, a JSON request, with h and returns the recorded answer.
func Do(h http.Handler, r Req) *httptest.ResponseRecorder {
	if r.Method == "" {
		r.Method = http.MethodGet
	}
	hr := httptest.NewRequest(r.Method, r.Path, strings.NewReader(r.Body))
	if r.Host != "" {
		hr.Host = r.Host
	}
	if r.Remote != "" {
		hr.RemoteAddr = r.Remote
	}
	hr.Header.Set("Content-Type", "application/json")
	if r.Origin != "" {
		hr.Header.Set("Origin", r.Origin)
	}
	for k, v := range r.Header {
		hr.Header.Set(k, v)
	}
	if r.Ctx != nil {
		hr = hr.WithContext(r.Ctx)
	}
	for _, c := range r.Cookies {
		hr.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	return rec
}

// SessionOf is the session cookie rec sets, under either name, nil when it sets none.
func SessionOf(rec *httptest.ResponseRecorder) *http.Cookie {
	if ck := CookieOf(rec, auth.SessionCookie); ck != nil {
		return ck
	}
	return CookieOf(rec, auth.SecureSessionCookie)
}

// CookieOf is the cookie name that rec sets, nil when it sets none.
func CookieOf(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// StatusOf is the status the API answers each error code with.
var StatusOf = map[string]int{
	"invalid":     http.StatusBadRequest,
	"cross_repo":  http.StatusBadRequest,
	"not_found":   http.StatusNotFound,
	"forbidden":   http.StatusConflict,
	"conflict":    http.StatusConflict,
	"unavailable": http.StatusBadGateway,
	"internal":    http.StatusInternalServerError,
}

// AssertError checks the error shape and StatusOf's status for code, and returns the message.
func AssertError(t *testing.T, rec *httptest.ResponseRecorder, code string) string {
	t.Helper()
	if rec.Code != StatusOf[code] {
		t.Errorf("status = %d, want %d for %s (body %s)", rec.Code, StatusOf[code], code, rec.Body.String())
	}
	var got struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error.Code != code || got.Error.Message == "" {
		t.Errorf("body = %s, want error code %q with a message", rec.Body.String(), code)
	}
	return got.Error.Message
}

// WantError fails unless rec answers status with the error code.
func WantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct {
		Error struct{ Code, Message string }
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != status || body.Error.Code != code {
		t.Fatalf("status %d %s, want %d %s: %s", rec.Code, body.Error.Code, status, code, rec.Body)
	}
}

// Decode requires rec to answer status want and decodes its body into T.
func Decode[T any](t *testing.T, rec *httptest.ResponseRecorder, want int) T {
	t.Helper()
	var out T
	if rec.Code != want {
		t.Fatalf("status %d, want %d: %s", rec.Code, want, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body)
	}
	return out
}

// Created decodes the object a 201 answers with.
func Created[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	return Decode[T](t, rec, http.StatusCreated)
}
