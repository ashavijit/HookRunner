package main

import (
	"os"
	"testing"
)

func TestRun_Help(t *testing.T) {
	origArgs := os.Args
	defer func() { os.Args = origArgs }()
	os.Args = []string{"hookrunner", "--help"}
	if code := run(); code != 0 {
		t.Errorf("expected exit code 0, got %d", code)
	}
	os.Args = []string{"hookrunner", "nonexistent-subcommand"}
	if code := run(); code == 0 {
		t.Error("expected non-zero exit code for invalid subcommand")
	}
	os.Args = []string{"hookrunner", "run", "pre-commit"}
	t.Chdir(t.TempDir())
	if code := run(); code == 0 {
		t.Error("expected non-zero exit code when no hooks.yaml exists")
	}

	// Trigger ExitError path in run()
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/hooks.yaml", []byte("hooks:\n  pre-commit:\n    - tool: go\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	os.Args = []string{"hookrunner", "validate"}
	if code := run(); code != 1 {
		t.Errorf("expected exit code 1 for ExitError, got %d", code)
	}
}
