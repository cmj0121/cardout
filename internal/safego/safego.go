// Package safego runs background work so that a panic in it is logged instead of ending the
// process.
package safego

import (
	"fmt"
	"runtime/debug"

	"github.com/rs/zerolog"
)

// PanicError is a panic recovered from the work named Name, with the stack it was raised on.
type PanicError struct {
	Name  string
	Value any
	Stack []byte
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("%s panicked: %v", e.Name, e.Value)
}

// Call runs fn and returns a *PanicError when it panics, nil otherwise.
func Call(name string, fn func()) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = &PanicError{Name: name, Value: v, Stack: debug.Stack()}
		}
	}()
	fn()
	return nil
}

// Do runs fn, logging a panic as one ERR with its stack; it reports whether fn panicked.
func Do(logger zerolog.Logger, name string, fn func()) bool {
	err := Call(name, fn)
	if err == nil {
		return false
	}
	Log(logger, err.(*PanicError))
	return true
}

// Go runs fn in a new goroutine as Do does.
func Go(logger zerolog.Logger, name string, fn func()) {
	go Do(logger, name, fn)
}

// Log writes p as one ERR with the goroutine's name, the panic value and its stack.
func Log(logger zerolog.Logger, p *PanicError) {
	logger.Error().Str("goroutine", p.Name).Str("panic", fmt.Sprint(p.Value)).Str("stack", string(p.Stack)).
		Msg("recovered a panic in a background goroutine")
}
