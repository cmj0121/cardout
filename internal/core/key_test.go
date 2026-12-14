// Tests of card keys and repository hashes.

package core

import "testing"

func TestKeys(t *testing.T) {
	if got := CardKey("0A1B2C3D", 7); got != "CO-0A1B2C3D-7" {
		t.Errorf("CardKey = %s", got)
	}
	if got := ShortKey(7); got != "CO-7" {
		t.Errorf("ShortKey = %s", got)
	}
	for key, want := range map[string]string{
		"CO-0A1B2C3D-7":  "0A1B2C3D",
		"CO-0A1B2C3D-10": "0A1B2C3D",
		"CO-0a1b2c3d-7":  "",
		"CO-0A1B2C3D-0":  "",
		"CO-0A1B2C3D-07": "",
		"CO-0A1B2C3-7":   "",
		"CO-7":           "",
		"":               "",
	} {
		if hash, ok := KeyRepo(key); hash != want || ok != (want != "") {
			t.Errorf("KeyRepo(%q) = %q, %v", key, hash, ok)
		}
	}
	for key, want := range map[string]string{
		"CO-7":          "7",
		"CO-120":        "120",
		"CO-0":          "",
		"CO-07":         "",
		"co-7":          "",
		"CO-0A1B2C3D-7": "",
	} {
		if id, ok := ShortKeyID(key); id != want || ok != (want != "") {
			t.Errorf("ShortKeyID(%q) = %q, %v", key, id, ok)
		}
	}
	for hash, want := range map[string]bool{"0A1B2C3D": true, "0a1b2c3d": false, "0A1B2C3": false, "0A1B2C3DE": false, "0A1B2C3G": false} {
		if ValidHash(hash) != want {
			t.Errorf("ValidHash(%q) != %v", hash, want)
		}
	}
}
