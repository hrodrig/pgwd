package openbsd

import (
	"strings"
	"testing"
)

func TestPledgePromises_sqliteAndHTTP(t *testing.T) {
	for _, want := range []string{"stdio", "rpath", "wpath", "cpath", "flock", "inet", "dns"} {
		if !strings.Contains(PledgePromises, want) {
			t.Errorf("PledgePromises missing %q: %q", want, PledgePromises)
		}
	}
	for _, no := range []string{"proc", "exec"} {
		// Word-boundary style: promise names are space-separated.
		for _, p := range strings.Fields(PledgePromises) {
			if p == no {
				t.Errorf("PledgePromises must not include %q: %q", no, PledgePromises)
			}
		}
	}
}

func TestApplyPledge_stubDoesNotPanic(t *testing.T) {
	ApplyPledge()
}
