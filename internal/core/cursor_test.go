package core

import (
	"math"
	"testing"
)

func TestCardCursorRoundTrip(t *testing.T) {
	for _, c := range []CardCursor{{0, 1}, {-5, 7}, {math.MaxInt64, math.MaxInt32}, {math.MinInt64, 0}} {
		got, err := ParseCardCursor(c.Encode())
		if err != nil || got != c {
			t.Fatalf("round trip %+v: got %+v, %v", c, got, err)
		}
	}
}

func TestCardCursorRejectsBadText(t *testing.T) {
	good := CardCursor{Rank: 3, ID: 4}.Encode()
	for _, s := range []string{
		"", "!!!!", good + "=", good + "A", "AA", // empty, not base64url, padded, trailing bits, too short
		"AgYI",                        // version 2
		"AYCAgIA",                     // rank varint never ends
		"AQYIAA",                      // a byte after the id
		"AYYACA",                      // rank 3 written with a padding byte
		CardCursor{3, 1}.Encode()[:2], // cut short
		"AQb__________wE",             // id beyond int32
	} {
		if _, err := ParseCardCursor(s); CodeOf(err) != Invalid {
			t.Errorf("ParseCardCursor(%q) = %v, want Invalid", s, err)
		}
	}
}

func TestCardCursorAfter(t *testing.T) {
	c := CardCursor{Rank: 10, ID: 5}
	if !c.After(11, 1) || !c.After(10, 6) || c.After(10, 5) || c.After(9, 99) {
		t.Fatal("After does not follow rank, then ID")
	}
}
