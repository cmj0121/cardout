// The opaque cursor that continues a card list after the last card of a page.

package core

import (
	"encoding/base64"
	"encoding/binary"
	"math"
)

// cardCursorV1 is the first byte of a version 1 card cursor: then the last card's rank (a
// varint) and its ID (a uvarint).
const cardCursorV1 = 1

// CardCursor is where a card list stopped: the rank and ID of the last card it returned.
type CardCursor struct {
	Rank int64
	ID   int
}

// Encode returns c as the opaque text a client hands back: unpadded base64url.
func (c CardCursor) Encode() string {
	b := []byte{cardCursorV1}
	b = binary.AppendVarint(b, c.Rank)
	b = binary.AppendUvarint(b, uint64(c.ID))
	return base64.RawURLEncoding.EncodeToString(b)
}

// After reports whether a card at rank and id comes after c in rank order.
func (c CardCursor) After(rank int64, id int) bool {
	return rank > c.Rank || rank == c.Rank && id > c.ID
}

// ParseCardCursor reads a cursor Encode wrote; anything else is Invalid.
func ParseCardCursor(s string) (CardCursor, error) {
	bad := Errorf(Invalid, "bad cursor")
	if s == "" || len(s) > 64 {
		return CardCursor{}, bad
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(b) < 3 || b[0] != cardCursorV1 {
		return CardCursor{}, bad
	}
	rank, n := binary.Varint(b[1:])
	if n <= 0 {
		return CardCursor{}, bad
	}
	id, m := binary.Uvarint(b[1+n:])
	if m <= 0 || 1+n+m != len(b) || id > math.MaxInt32 {
		return CardCursor{}, bad
	}
	c := CardCursor{Rank: rank, ID: int(id)}
	if c.Encode() != s { // one text per cursor: no padding varints
		return CardCursor{}, bad
	}
	return c, nil
}
