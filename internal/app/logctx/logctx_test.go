package logctx

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

type reqKey struct{}

func TestOf(t *testing.T) {
	var out, reqOut bytes.Buffer
	fallback, request := zerolog.New(&out), zerolog.New(&reqOut)
	pick := Func(func(ctx context.Context, fb *zerolog.Logger) *zerolog.Logger {
		if ctx.Value(reqKey{}) == nil {
			return fb
		}
		return &request
	})
	bg := context.Background()
	inReq := context.WithValue(bg, reqKey{}, true)

	Func(nil).Of(inReq, &fallback).Info().Msg("nil func")
	pick.Of(bg, &fallback).Info().Msg("background")
	pick.Of(inReq, &fallback).Info().Msg("request")
	if got := out.String(); !strings.Contains(got, "nil func") || !strings.Contains(got, "background") || strings.Contains(got, `"request"`) {
		t.Fatalf("fallback logged %s", got)
	}
	if got := reqOut.String(); !strings.Contains(got, `"message":"request"`) || strings.Contains(got, "background") {
		t.Fatalf("the request's logger logged %s", got)
	}
}
