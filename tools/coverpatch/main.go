// Command coverpatch fails when changed coverable statements are below a minimum %.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("coverpatch", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	profile := fs.String("profile", "coverage.out", "go coverprofile path")
	base := fs.String("base", "", "git base commit/ref for patch (required)")
	minPct := fs.Float64("min", 80, "minimum patch coverage percent")
	repo := fs.String("C", ".", "repository root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*base) == "" {
		fmt.Fprintln(os.Stderr, "coverpatch: -base is required")
		return 2
	}

	root, err := filepath.Abs(*repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "coverpatch: %v\n", err)
		return 2
	}
	mod, err := ModulePath(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "coverpatch: %v\n", err)
		return 2
	}
	prof, err := ParseProfile(*profile, mod)
	if err != nil {
		fmt.Fprintf(os.Stderr, "coverpatch: parse profile: %v\n", err)
		return 2
	}
	changed, err := ChangedLines(root, *base)
	if err != nil {
		fmt.Fprintf(os.Stderr, "coverpatch: changed lines: %v\n", err)
		return 2
	}
	res := Evaluate(prof, changed)
	pct := res.Pct()
	fmt.Printf("Patch coverage: %.1f%% (%d/%d coverable changed statements; minimum %.0f%%)\n",
		pct, res.Covered, res.Coverable, *minPct)
	if res.Coverable == 0 {
		fmt.Println("No coverable changed statements; gate passes.")
		return 0
	}
	if pct+1e-9 < *minPct {
		fmt.Fprintf(os.Stderr, "Error: patch coverage %.1f%% is below %.0f%% — add tests for changed lines\n", pct, *minPct)
		return 1
	}
	return 0
}
