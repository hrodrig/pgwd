package coverpatch

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseUnifiedDiff_addedLines(t *testing.T) {
	diff := `diff --git a/internal/foo/bar.go b/internal/foo/bar.go
--- a/internal/foo/bar.go
+++ b/internal/foo/bar.go
@@ -10,0 +11,2 @@
+func Hello() {
+	return
}
diff --git a/internal/foo/bar_test.go b/internal/foo/bar_test.go
--- a/internal/foo/bar_test.go
+++ b/internal/foo/bar_test.go
@@ -1,0 +2 @@
+func TestHello(t *testing.T) {}
diff --git a/README.md b/README.md
--- a/README.md
+++ b/README.md
@@ -1,0 +2 @@
+note
`
	got, err := ParseUnifiedDiff(diff)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["internal/foo/bar_test.go"]; ok {
		t.Fatal("test files must be skipped")
	}
	if _, ok := got["README.md"]; ok {
		t.Fatal("non-go files must be skipped")
	}
	lines := got["internal/foo/bar.go"]
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %v", lines)
	}
	if _, ok := lines[11]; !ok {
		t.Fatalf("missing line 11: %v", lines)
	}
	if _, ok := lines[12]; !ok {
		t.Fatalf("missing line 12: %v", lines)
	}
}

func TestEvaluate_patchPct(t *testing.T) {
	profile := map[string][]Block{
		"internal/foo/bar.go": {
			{StartLine: 11, EndLine: 12, NumStmt: 2, Count: 1},
			{StartLine: 20, EndLine: 20, NumStmt: 1, Count: 0},
		},
	}
	changed := map[string]map[int]struct{}{
		"internal/foo/bar.go": {11: {}, 12: {}, 20: {}, 99: {}},
	}
	res := Evaluate(profile, changed)
	// lines 11–12 covered, 20 uncovered; 99 not in profile → not coverable
	if res.Coverable != 3 || res.Covered != 2 {
		t.Fatalf("got %+v", res)
	}
	if pct := res.Pct(); pct < 66.6 || pct > 66.7 {
		t.Fatalf("pct=%v", pct)
	}
}

func TestEvaluate_oneLineInLargeUncoveredBlock(t *testing.T) {
	// Changing one line inside a large untested function must cost 1, not NumStmt.
	profile := map[string][]Block{
		"internal/cli/cli.go": {
			{StartLine: 100, EndLine: 200, NumStmt: 53, Count: 0},
		},
	}
	changed := map[string]map[int]struct{}{
		"internal/cli/cli.go": {157: {}},
	}
	res := Evaluate(profile, changed)
	if res.Coverable != 1 || res.Covered != 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestParseProfile_stripsModule(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.out")
	content := "mode: atomic\n" +
		"github.com/hrodrig/pgwd/internal/foo/bar.go:11.1,12.2 2 1\n" +
		"github.com/hrodrig/pgwd/internal/foo/bar.go:20.1,20.2 1 0\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ParseProfile(path, "github.com/hrodrig/pgwd")
	if err != nil {
		t.Fatal(err)
	}
	blocks := got["internal/foo/bar.go"]
	if len(blocks) != 2 {
		t.Fatalf("got %#v", got)
	}
	if blocks[0].Count != 1 || blocks[0].NumStmt != 2 || blocks[1].Count != 0 {
		t.Fatalf("counts: %#v", blocks)
	}
}

func TestResultPct_empty(t *testing.T) {
	if (Result{}).Pct() != 100 {
		t.Fatal("empty patch should be 100%")
	}
}

func TestRun_missingBase(t *testing.T) {
	if code := Run(nil, io.Discard, io.Discard); code != 2 {
		t.Fatalf("want exit 2, got %d", code)
	}
}

func TestRun_missingProfile(t *testing.T) {
	root := t.TempDir()
	mustRun(t, root, "git", "init")
	mustRun(t, root, "git", "config", "user.email", "test@example.com")
	mustRun(t, root, "git", "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "base")
	base := strings.TrimSpace(mustOutput(t, root, "git", "rev-parse", "HEAD"))
	code := Run([]string{"-C", root, "-profile", filepath.Join(root, "missing.out"), "-base", base}, io.Discard, io.Discard)
	if code != 2 {
		t.Fatalf("want exit 2, got %d", code)
	}
}

func TestModulePath(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ModulePath(root)
	if err != nil || got != "example.com/x" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := ModulePath(t.TempDir()); err == nil {
		t.Fatal("expected error for missing go.mod")
	}
	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, "go.mod"), []byte("go 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ModulePath(empty); err == nil {
		t.Fatal("expected error when module line missing")
	}
}

func TestParseProfile_badLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.out")
	if err := os.WriteFile(path, []byte("mode: set\nnot-a-valid-line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseProfile(path, "m"); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestRun_passesOnCoveredPatch(t *testing.T) {
	root := t.TempDir()
	mustRun(t, root, "git", "init")
	mustRun(t, root, "git", "config", "user.email", "test@example.com")
	mustRun(t, root, "git", "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "a.go"), []byte("package pkg\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "base")
	base := strings.TrimSpace(mustOutput(t, root, "git", "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(pkg, "a.go"), []byte("package pkg\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "change")

	profile := filepath.Join(root, "coverage.out")
	// Lines 3–4 are the changed body of A(); mark them covered.
	content := "mode: set\nexample.com/app/pkg/a.go:3.16,5.2 2 1\n"
	if err := os.WriteFile(profile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	code := Run([]string{"-C", root, "-profile", profile, "-base", base, "-min", "80"}, io.Discard, io.Discard)
	if code != 0 {
		t.Fatalf("want exit 0, got %d", code)
	}
}

func TestRun_failsBelowMin(t *testing.T) {
	root := t.TempDir()
	mustRun(t, root, "git", "init")
	mustRun(t, root, "git", "config", "user.email", "test@example.com")
	mustRun(t, root, "git", "config", "user.name", "test")
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "a.go"), []byte("package pkg\n\nfunc A() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "base")
	base := strings.TrimSpace(mustOutput(t, root, "git", "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(pkg, "a.go"), []byte("package pkg\n\nfunc A() int {\n\treturn 2\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "git", "add", ".")
	mustRun(t, root, "git", "commit", "-m", "change")

	profile := filepath.Join(root, "coverage.out")
	content := "mode: set\nexample.com/app/pkg/a.go:3.16,5.2 2 0\n"
	if err := os.WriteFile(profile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	code := Run([]string{"-C", root, "-profile", profile, "-base", base, "-min", "80"}, io.Discard, io.Discard)
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
}

func mustRun(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func mustOutput(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	return string(out)
}
