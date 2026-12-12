package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectAndAffectedPackages(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"svc/a", "svc/b", "apps/web", "crates/core"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}

	goWork := "go 1.24\n\nuse (\n\t./svc/a\n\t\"./svc/b\"\n)\n"
	if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte(goWork), 0600); err != nil {
		t.Fatal(err)
	}
	pnpm := "packages:\n  - 'apps/*'\n"
	if err := os.WriteFile(filepath.Join(dir, "pnpm-workspace.yaml"), []byte(pnpm), 0600); err != nil {
		t.Fatal(err)
	}
	pkgJSON := `{"workspaces": {"packages": ["apps/*"]}}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkgJSON), 0600); err != nil {
		t.Fatal(err)
	}
	cargo := "[workspace]\nmembers = [\"crates/*\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "Cargo.toml"), []byte(cargo), 0600); err != nil {
		t.Fatal(err)
	}

	pkgs := DetectPackages(dir)
	if len(pkgs) != 4 {
		t.Fatalf("expected 4 packages, got %v", pkgs)
	}

	affected := AffectedPackages(dir, []string{"svc/a/main.go", "apps/web/index.ts", "README.md"})
	if len(affected) != 2 || affected[0] != "apps/web" || affected[1] != "svc/a" {
		t.Errorf("unexpected affected packages: %v", affected)
	}

	if got := AffectedPackages(t.TempDir(), []string{"a.go"}); got != nil {
		t.Errorf("expected nil for non-workspace dir, got %v", got)
	}

	singleGoWork := "use ./svc/a\n"
	if res := parseGoWork(singleGoWork); len(res) != 1 || res[0] != "./svc/a" {
		t.Errorf("unexpected single use parseGoWork: %v", res)
	}
}
