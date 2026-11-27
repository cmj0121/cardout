package version

import "testing"

func TestStringDefaults(t *testing.T) {
	if got, want := String(), "dev (unknown)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}

func TestStringOverridden(t *testing.T) {
	origVersion, origCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = origVersion, origCommit })

	Version, Commit = "0.1.0", "5d05e452"
	if got, want := String(), "0.1.0 (5d05e452)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
