// The two channels, a Slack incoming webhook and Telegram's sendMessage, as plain JSON posts.

package adminalert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The reasons a send fails, the only words about a failure that are logged or answered: the
// HTTP client's errors carry the URL, which holds the Slack webhook or the Telegram token.
const (
	ReasonRefused     = "refused"      // the channel answered an error: a wrong URL, token or chat
	ReasonRateLimited = "rate_limited" // 429
	ReasonTimeout     = "timeout"
	ReasonUnreachable = "unreachable" // no answer, or a server error
)

// sendError is a failed send, without the error it came from.
type sendError struct {
	reason     string
	status     int           // the HTTP status; 0 without an answer
	retryAfter time.Duration // a 429's wait; 0 when it named none
}

func (e *sendError) Error() string { return e.reason }

// The channels' names, the only values Channels, a Result and OnFailure name one by.
const (
	ChannelSlack    = "slack"
	ChannelTelegram = "telegram"
)

type channel interface {
	name() string
	send(ctx context.Context, text string) *sendError
}

// slack posts to an incoming webhook as plain text: mrkdwn off, so * _ ~ ` format nothing, and
// &, < and >, which Slack reads as markup still, escaped.
type slack struct {
	url    string
	client *http.Client
}

func (slack) name() string { return ChannelSlack }

func (s slack) send(ctx context.Context, text string) *sendError {
	resp, err := postJSON(ctx, s.client, s.url, map[string]any{"text": slackEscape(text), "mrkdwn": false})
	if err != nil {
		return err
	}
	if resp.status == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(strings.TrimSpace(resp.header.Get("Retry-After")))
		return &sendError{reason: ReasonRateLimited, status: resp.status, retryAfter: time.Duration(max(secs, 0)) * time.Second}
	}
	return statusError(resp.status)
}

var slackEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func slackEscape(s string) string { return slackEscaper.Replace(s) }

// telegram posts to the Bot API's sendMessage, whose URL holds the token; text is plain, with no
// parse_mode, so nothing in it is markup.
type telegram struct {
	url    string
	chat   string
	client *http.Client
}

func (telegram) name() string { return ChannelTelegram }

func (t telegram) send(ctx context.Context, text string) *sendError {
	resp, err := postJSON(ctx, t.client, t.url, map[string]any{"chat_id": t.chat, "text": text, "link_preview_options": map[string]bool{"is_disabled": true}})
	if err != nil {
		return err
	}
	var answer struct {
		OK         bool `json:"ok"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	_ = json.Unmarshal(resp.body, &answer)
	if resp.status == http.StatusTooManyRequests {
		return &sendError{reason: ReasonRateLimited, status: resp.status, retryAfter: time.Duration(max(answer.Parameters.RetryAfter, 0)) * time.Second}
	}
	if err := statusError(resp.status); err != nil {
		return err
	}
	if !answer.OK {
		return &sendError{reason: ReasonRefused, status: resp.status}
	}
	return nil
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

// postJSON posts v to url. Its error is only a reason: the client's would name url.
func postJSON(ctx context.Context, client *http.Client, url string, v any) (answer, *sendError) {
	body, err := json.Marshal(v)
	if err != nil {
		return answer{}, &sendError{reason: ReasonRefused}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return answer{}, &sendError{reason: ReasonUnreachable}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
			return answer{}, &sendError{reason: ReasonTimeout}
		}
		return answer{}, &sendError{reason: ReasonUnreachable}
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return answer{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// statusError is the failure an HTTP status means, nil for success.
func statusError(status int) *sendError {
	switch {
	case status >= 200 && status < 300:
		return nil
	case status >= 500:
		return &sendError{reason: ReasonUnreachable, status: status}
	default:
		return &sendError{reason: ReasonRefused, status: status}
	}
}
