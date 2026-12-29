// The HTTP side of the GitHub client: requests, conditional reads, paging and the rate-limit back-off.

package gitsrc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxBody bounds one API response (a .cardout.yaml or a page of 100 commits).
const maxBody = 8 << 20

var linkNext = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// The classes of a failed GitHub API call, the only values an Observer's APIError is given.
const (
	ClassRateLimited  = "rate_limited" // 429, or a 403 that names a rate limit
	ClassUnauthorized = "unauthorized" // 401 or 403
	ClassNotFound     = "not_found"    // 404 or 410, where the call needs what it names
	ClassServer       = "server"       // 5xx
	ClassNetwork      = "network"      // no answer, or one that could not be read
	ClassOther        = "other"        // any other status, or an answer over maxBody
)

// Observer hears of the GitHub client's failed calls, for the metrics; a nil func hears nothing.
type Observer struct {
	// APIError is called once per request that failed its caller, with its class: GitHub did
	// not answer, or answered a status the call returns as an error. An answer a read takes
	// for "absent" (404, 409, 422) is no error, and a call refused during a back-off made no
	// request.
	APIError func(class string)
	// RateLimitPause is called when a rate-limit answer starts a token's back-off.
	RateLimitPause func()
}

// Option sets up a GitHub client as it is built.
type Option func(*github)

// WithObserver makes the client tell o of its failed calls.
func WithObserver(o Observer) Option {
	return func(g *github) {
		if o.APIError != nil {
			g.obs.APIError = o.APIError
		}
		if o.RateLimitPause != nil {
			g.obs.RateLimitPause = o.RateLimitPause
		}
	}
}

// failed tells the observer of the class of resp, an answer the call returns as an error.
func (g *github) failed(resp *http.Response) {
	switch {
	case rateLimited(resp):
		g.obs.APIError(ClassRateLimited)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		g.obs.APIError(ClassUnauthorized)
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		g.obs.APIError(ClassNotFound)
	case resp.StatusCode >= 500:
		g.obs.APIError(ClassServer)
	default:
		g.obs.APIError(ClassOther)
	}
}

// newAPIRequest builds a GitHub API request accepting accept, authorised by token when set.
func newAPIRequest(ctx context.Context, method, u, accept, token string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

// closeBody drains what is left of a response body, so its connection can be reused, and
// closes it. The answer has already been read or judged by its status, so neither the drain
// nor the close has an error worth reporting.
func closeBody(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxBody))
	_ = body.Close()
}

// get fetches u, revalidating a cached response with If-None-Match. found is false on 404 / 422
// (unknown path or ref) and on 409 (an empty repository); next is the Link rel="next" URL.
func (g *github) get(ctx context.Context, src Source, u, accept string) (body []byte, next string, found bool, err error) {
	return g.fetch(ctx, src, u, accept, true)
}

// fetch is get, caching the response only when cache is set.
func (g *github) fetch(ctx context.Context, src Source, u, accept string, cache bool) (body []byte, next string, found bool, err error) {
	key := cacheKey(u, src.Token)
	var prev cached
	g.mu.Lock()
	until := g.backoff[tokenKey(src.Token)]
	if cache {
		prev, _ = g.etags.get(key)
	}
	g.mu.Unlock()
	if prev.url != u {
		prev = cached{}
	}
	if g.now().Before(until) {
		return nil, "", false, &ReadError{Reason: ReasonRateLimited, Until: until}
	}

	req, err := newAPIRequest(ctx, http.MethodGet, u, accept, src.Token, nil)
	if err != nil {
		return nil, "", false, readErr(ReasonUnsupported)
	}
	if prev.etag != "" {
		req.Header.Set("If-None-Match", prev.etag)
	}
	resp, err := g.hc.Do(req)
	if err != nil {
		g.logger.Debug().Err(err).Str("url", u).Msg("github request failed")
		g.obs.APIError(ClassNetwork)
		return nil, "", false, readErr(ReasonNetwork)
	}
	defer closeBody(resp.Body)

	switch {
	case resp.StatusCode == http.StatusNotModified && prev.etag != "":
		return prev.body, prev.next, true, nil
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			g.logger.Debug().Err(err).Str("url", u).Msg("github response unreadable")
			g.obs.APIError(ClassNetwork)
			return nil, "", false, readErr(ReasonNetwork)
		}
		if len(body) > maxBody {
			g.logger.Debug().Str("url", u).Int("limit", maxBody).Msg("github response too large")
			g.obs.APIError(ClassOther)
			return nil, "", false, readErr(ReasonTooLarge)
		}
		var next string
		if m := linkNext.FindStringSubmatch(resp.Header.Get("Link")); m != nil && strings.HasPrefix(m[1], g.api+"/") {
			next = m[1]
		}
		if etag := resp.Header.Get("ETag"); cache && etag != "" {
			g.mu.Lock()
			g.etags.put(key, cached{url: u, etag: etag, body: body, next: next})
			g.mu.Unlock()
		}
		return body, next, true, nil
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusUnprocessableEntity,
		resp.StatusCode == http.StatusConflict:
		return nil, "", false, nil
	case rateLimited(resp):
		g.failed(resp)
		return nil, "", false, g.limit(resp, src.Token)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		g.logger.Debug().Int("status", resp.StatusCode).Str("url", u).Msg("github refused the request")
		g.failed(resp)
		return nil, "", false, readErr(ReasonAuth)
	default:
		g.logger.Debug().Int("status", resp.StatusCode).Str("url", u).Msg("github request failed")
		g.failed(resp)
		return nil, "", false, readErr(ReasonNetwork)
	}
}

// rateLimited reports whether resp is GitHub's rate-limit answer.
func rateLimited(resp *http.Response) bool {
	return resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusForbidden && (resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != "")
}

// limit backs token off until the rate limit resp names is over and returns the rate_limited error.
func (g *github) limit(resp *http.Response, token string) error {
	until := g.retryAt(resp.Header)
	now := g.now()
	g.mu.Lock()
	for k, t := range g.backoff {
		if !now.Before(t) {
			delete(g.backoff, k)
		}
	}
	_, paused := g.backoff[tokenKey(token)]
	g.backoff[tokenKey(token)] = until
	g.mu.Unlock()
	if !paused {
		g.obs.RateLimitPause()
	}
	g.logger.Warn().Int("status", resp.StatusCode).Bool("token", token != "").Time("until", until).
		Msg("github rate limit: backing off")
	return &ReadError{Reason: ReasonRateLimited, Until: until}
}

// retryAt reads Retry-After (seconds) or X-RateLimit-Reset (epoch seconds); one minute when neither is usable.
func (g *github) retryAt(h http.Header) time.Time {
	now := g.now()
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s > 0 {
		return now.Add(time.Duration(s) * time.Second)
	}
	if s, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		if t := time.Unix(s, 0); t.After(now) {
			return t
		}
	}
	return now.Add(time.Minute)
}

// send makes one write request with a JSON payload; any 2xx answer succeeds. Failures are
// ReadErrors as fetch returns them: 404 and 410 not_found, 422 unsupported.
func (g *github) send(ctx context.Context, token, method, u string, payload any) error {
	_, err := g.write(ctx, token, method, u, payload, false)
	return err
}

// sendRead is send returning the body of the 2xx answer. A body cut short or over maxBody is a
// network error: the write may have been made.
func (g *github) sendRead(ctx context.Context, token, method, u string, payload any) ([]byte, error) {
	return g.write(ctx, token, method, u, payload, true)
}

// write is send, returning the body of the 2xx answer when read is set.
func (g *github) write(ctx context.Context, token, method, u string, payload any, read bool) ([]byte, error) {
	g.mu.Lock()
	until := g.backoff[tokenKey(token)]
	g.mu.Unlock()
	if g.now().Before(until) {
		return nil, &ReadError{Reason: ReasonRateLimited, Until: until}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, readErr(ReasonUnsupported)
	}
	req, err := newAPIRequest(ctx, method, u, "application/vnd.github+json", token, bytes.NewReader(data))
	if err != nil {
		return nil, readErr(ReasonUnsupported)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.hc.Do(req)
	if err != nil {
		g.logger.Debug().Err(err).Str("method", method).Str("url", u).Msg("github request failed")
		g.obs.APIError(ClassNetwork)
		return nil, readErr(ReasonNetwork)
	}
	defer closeBody(resp.Body)
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if !read {
			return nil, nil
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			g.logger.Debug().Err(err).Str("method", method).Str("url", u).Msg("github response unreadable")
			g.obs.APIError(ClassNetwork)
			return nil, readErr(ReasonNetwork)
		}
		if len(body) > maxBody {
			g.logger.Debug().Str("method", method).Str("url", u).Int("limit", maxBody).Msg("github response too large")
			g.obs.APIError(ClassOther)
			return nil, readErr(ReasonNetwork)
		}
		return body, nil
	}
	g.failed(resp)
	switch {
	case rateLimited(resp):
		return nil, g.limit(resp, token)
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusGone:
		return nil, readErr(ReasonNotFound)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		g.logger.Debug().Int("status", resp.StatusCode).Str("method", method).Str("url", u).Msg("github refused the request")
		return nil, readErr(ReasonAuth)
	case resp.StatusCode == http.StatusUnprocessableEntity:
		return nil, readErr(ReasonUnsupported)
	default:
		g.logger.Debug().Int("status", resp.StatusCode).Str("method", method).Str("url", u).Msg("github request failed")
		return nil, readErr(ReasonNetwork)
	}
}
