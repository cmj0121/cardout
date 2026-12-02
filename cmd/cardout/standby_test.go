package main

import (
	"testing"

	"github.com/rs/zerolog"
)

func TestStandbyWriteTimeout(t *testing.T) {
	s, err := listenStandby("127.0.0.1:0", nil, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.shutdown)
	if s.srv.WriteTimeout <= 0 {
		t.Errorf("standby WriteTimeout = %v, want a deadline", s.srv.WriteTimeout)
	}
}
