// Bridges to the package's internals for its external tests.

package ops

import "time"

// The content types and the request id's header and shape, as the handlers answer them.
const (
	TextType        = textType
	XMLType         = xmlType
	HTMLType        = htmlType
	MarkdownType    = markdownType
	RequestIDHeader = requestIDHeader
)

var ValidRequestID = validRequestID

// SetReadyTTL makes the readiness probes built from now on cache for d; the result restores it.
func SetReadyTTL(d time.Duration) (restore func()) {
	old := readyTTL
	readyTTL = d
	return func() { readyTTL = old }
}
