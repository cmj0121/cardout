package core_test

import (
	"strings"
	"testing"

	"github.com/cmj0121/cardout/internal/core"
)

func TestCheckReview(t *testing.T) {
	if err := core.CheckReview("0A1B2C3D", core.ReviewApproved); err != nil {
		t.Errorf("approved = %v", err)
	}
	for review, want := range map[string]string{
		core.ReviewPending:  "waits for a CardOut admin's approval",
		core.ReviewRejected: "was rejected by a CardOut admin",
		"":                  "waits for", // an unknown state never opens a repository
	} {
		err := core.CheckReview("0A1B2C3D", review)
		if core.CodeOf(err) != core.NotApproved || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "0A1B2C3D") {
			t.Errorf("%q = %v, want not_approved saying %q", review, err, want)
		}
	}
}
