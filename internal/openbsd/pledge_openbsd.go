//go:build openbsd

package openbsd

import (
	"log"

	"golang.org/x/sys/unix"
)

// ApplyPledge restricts process capabilities using OpenBSD pledge(2).
// Call after opening the metrics store and HTTP listener (and after setupKube*
// when those are unused). See PledgePromises.
func ApplyPledge() {
	if err := unix.Pledge(PledgePromises, ""); err != nil {
		log.Printf("pgwd: pledge failed: %v", err)
		// Do not fatal; pgwd can still run, just less secure
	}
}
