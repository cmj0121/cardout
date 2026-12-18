// The error model: a code and a message for every failure a caller can act on.

package core

import (
	"errors"
	"fmt"
)

// Code classifies an Error; the API maps each to a status.
type Code string

const (
	Invalid   Code = "invalid"
	NotFound  Code = "not_found"
	CrossRepo Code = "cross_repo"
	Forbidden Code = "forbidden"
	Conflict  Code = "conflict"
	Busy      Code = "busy" // a write lock was not granted in time; retry later
	Quota     Code = "quota_exceeded"
	ReadOnly  Code = "read_only" // the workspace is over its plan past its grace period; see Settle

	NotApproved Code = "not_approved" // the repository waits for a CardOut admin's approval, or was rejected
)

// Error is a failure the caller caused or can act on, with its Code.
type Error struct {
	Code    Code
	Message string
}

func (e *Error) Error() string { return e.Message }

// Errorf is an *Error of code with a formatted message.
func Errorf(code Code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// CodeOf returns the code of err, or "" when err is not a *Error.
func CodeOf(err error) Code {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return ""
}
