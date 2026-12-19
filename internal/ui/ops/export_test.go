// Bridges to the package's internals for its external tests.

package ops

import (
	"time"

	"github.com/rs/zerolog"
)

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

// SetTableRowsTimeout makes a table size read wait at most d; the result restores it.
func SetTableRowsTimeout(d time.Duration) (restore func()) {
	old := tableRowsTimeout
	tableRowsTimeout = d
	return func() { tableRowsTimeout = old }
}

// DatabaseAt is Metrics.Database with now as the collector's clock.
func (m *Metrics) DatabaseAt(db Database, logger zerolog.Logger, now func() time.Time) {
	m.database(db, logger, now)
}

// TableRowsTTL is how old the table sizes get before they are read again.
const TableRowsTTL = tableRowsTTL
