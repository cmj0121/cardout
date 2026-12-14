// Bridges to the package's internals for its external tests.

package server

// The gates and the listener's checks, as Run composes them.
var (
	HostGuard       = hostGuard
	RemoteGate      = remoteGate
	ServiceGate     = serviceGate
	SecurityHeaders = securityHeaders
	ValidateListen  = validateListen
	CheckLoopback   = checkLoopback
	NewHTTPServer   = newHTTPServer
)

// The timeouts a test shortens.
var (
	ShutdownTimeout  = &shutdownTimeout
	ReadTimeout      = &readTimeout
	GateWriteTimeout = &gateWriteTimeout
	WriteTimeout     = &writeTimeout
)

// StreamCaps are the caps New gives its broker.
var StreamCaps = &streamCaps
