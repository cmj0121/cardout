// Tests of the error model.

package core

import (
	"errors"
	"fmt"
	"testing"
)

func TestCodeOf(t *testing.T) {
	if CodeOf(fmt.Errorf("wrap: %w", &Error{Code: NotFound})) != NotFound {
		t.Fatal("wrapped code lost")
	}
	if CodeOf(errors.New("x")) != "" || CodeOf(nil) != "" {
		t.Fatal("non-store error has a code")
	}
}
