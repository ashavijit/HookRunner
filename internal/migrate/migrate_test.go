package migrate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFromLefthook(t *testing.T) {
	yml := `
extends:
  - base.yaml
pre-commit:
  piped: true
  commands:
    lint:
      run: eslint {staged_files}
      glob: "*.js"
      stage_fixed: true
      skip:
        - merge
        - rebase
    fmt:
      run: prettier --write {staged_files}
      files: git diff --name-only
      root: frontend
      tags: [js]
      env:
        NODE_ENV: test
      only: CI
`
	cfg, err := FromLefthook([]byte(yml))
	if err != nil {
		t.Fatalf("FromLefthook failed: %v", err)
	}
	if len(cfg.Extends) != 1 || cfg.Extends[0] != "base.yaml" {
		t.Errorf("unexpected extends: %v", cfg.Extends)
	}
	hooks := cfg.GetHooks("pre-commit")
	if len(hooks) != 2 {
		t.Fatalf("expected 2 hooks, got %d", len(hooks))
	}
	if hooks[0].Name != "fmt" || hooks[1].Name != "lint" || hooks[1].After != "fmt" {
		t.Errorf("unexpected piped hook ordering: %+v", hooks)
	}
	if hooks[1].Skip != "merge,rebase" || hooks[0].Only != "CI" {
		t.Errorf("unexpected skip/only: %q / %q", hooks[1].Skip, hooks[0].Only)
	}
}

func TestFromPreCommit(t *testing.T) {
	yml := `
repos:
  - hooks:
      - id: black
        name: black-fmt
        entry: black
        files: "\\.py$"
        args: ["--check"]
      - id: pytest
        stages: ["pre-push"]
`
	cfg, err := FromPreCommit([]byte(yml))
	if err != nil {
		t.Fatalf("FromPreCommit failed: %v", err)
	}
	if len(cfg.GetHooks("pre-commit")) != 1 || len(cfg.GetHooks("pre-push")) != 1 {
		t.Errorf("unexpected stages: %+v", cfg.Hooks)
	}
}

func TestFromHuskyDir(t *testing.T) {
	dir := t.TempDir()
	husky := filepath.Join(dir, ".husky")
	if err := os.MkdirAll(husky, 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/usr/bin/env sh\n. \"$(dirname -- \"$0\")/_/husky.sh\"\nnpm test\n"
	//nolint:gosec // G306: test hook script must be executable
	if err := os.WriteFile(filepath.Join(husky, "pre-commit"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	cfg, src, err := DetectAndMigrate(dir)
	if err != nil {
		t.Fatalf("DetectAndMigrate failed: %v", err)
	}
	if src != ".husky" {
		t.Errorf("expected .husky, got %s", src)
	}
	if len(cfg.GetHooks("pre-commit")) != 1 || cfg.GetHooks("pre-commit")[0].Run != "npm test" {
		t.Errorf("unexpected husky hook: %+v", cfg.GetHooks("pre-commit"))
	}
}

func TestDetectAndMigrate_Errors(t *testing.T) {
	if _, _, err := DetectAndMigrate(t.TempDir()); err == nil {
		t.Error("expected error for empty dir")
	}
	if _, err := FromLefthook([]byte(":::invalid")); err == nil {
		t.Error("expected error for invalid lefthook yaml")
	}
	if _, err := FromPreCommit([]byte(":::invalid")); err == nil {
		t.Error("expected error for invalid pre-commit yaml")
	}
	if _, err := FromHuskyDir(t.TempDir()); err == nil {
		t.Error("expected error for empty husky dir")
	}

	// DetectAndMigrate for lefthook.yml and .pre-commit-config.yaml
	lhDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(lhDir, "lefthook.yml"), []byte("pre-commit:\n  commands:\n    a:\n      run: echo a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, src, err := DetectAndMigrate(lhDir); err != nil || src != "lefthook.yml" {
		t.Errorf("expected lefthook.yml migration, got src=%s err=%v", src, err)
	}
	pcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pcDir, ".pre-commit-config.yaml"), []byte("repos:\n  - hooks:\n      - id: lint\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, src, err := DetectAndMigrate(pcDir); err != nil || src != ".pre-commit-config.yaml" {
		t.Errorf("expected .pre-commit-config.yaml migration, got src=%s err=%v", src, err)
	}
}
