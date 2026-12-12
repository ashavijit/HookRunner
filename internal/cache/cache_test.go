package cache

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ashavijit/hookrunner/internal/config"
)

func TestNew(t *testing.T) {
	c := New("/tmp/work")
	expected := filepath.Join("/tmp/work", ".hookrunner", "cache")
	if c.dir != expected {
		t.Errorf("expected %s, got %s", expected, c.dir)
	}
}

func TestComputeHookHash(t *testing.T) {
	hash1 := ComputeHookHash("go", []string{"fmt", "./..."}, "\\.go$", "", "")
	hash2 := ComputeHookHash("go", []string{"fmt", "./..."}, "\\.go$", "", "")
	hash3 := ComputeHookHash("go", []string{"vet", "./..."}, "\\.go$", "", "")

	if hash1 != hash2 {
		t.Error("same inputs should produce same hash")
	}
	if hash1 == hash3 {
		t.Error("different inputs should produce different hash")
	}
}

func TestIsCached_Empty(t *testing.T) {
	tmpDir := t.TempDir()
	c := New(tmpDir)

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	cached, uncached := c.IsCached("lint", []string{testFile}, "abc123")

	if len(cached) != 0 {
		t.Errorf("expected 0 cached, got %d", len(cached))
	}
	if len(uncached) != 1 {
		t.Errorf("expected 1 uncached, got %d", len(uncached))
	}
}

func TestMarkPassed_ThenCached(t *testing.T) {
	tmpDir := t.TempDir()
	c := New(tmpDir)

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	hookHash := ComputeHookHash("go", []string{"fmt"}, "", "", "")

	err := c.MarkPassed("format", []string{testFile}, hookHash)
	if err != nil {
		t.Fatalf("MarkPassed failed: %v", err)
	}

	cached, uncached := c.IsCached("format", []string{testFile}, hookHash)

	if len(cached) != 1 {
		t.Errorf("expected 1 cached, got %d", len(cached))
	}
	if len(uncached) != 0 {
		t.Errorf("expected 0 uncached, got %d", len(uncached))
	}
}

func TestInvalidate(t *testing.T) {
	tmpDir := t.TempDir()
	c := New(tmpDir)

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	hookHash := "abc123"
	if err := c.MarkPassed("lint", []string{testFile}, hookHash); err != nil {
		t.Fatal(err)
	}
	if err := c.Invalidate("lint", []string{testFile}, hookHash); err != nil {
		t.Fatal(err)
	}

	cached, _ := c.IsCached("lint", []string{testFile}, hookHash)
	if len(cached) != 0 {
		t.Error("file should not be cached after invalidate")
	}
}

func TestClear(t *testing.T) {
	tmpDir := t.TempDir()
	c := New(tmpDir)

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := c.MarkPassed("lint", []string{testFile}, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(c.dir); !os.IsNotExist(err) {
		t.Error("cache dir should not exist after clear")
	}
}

func TestFileChange_InvalidatesCache(t *testing.T) {
	tmpDir := t.TempDir()
	c := New(tmpDir)

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	hookHash := "abc123"
	if err := c.MarkPassed("lint", []string{testFile}, hookHash); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(testFile, []byte("package main // modified"), 0600); err != nil {
		t.Fatal(err)
	}

	cached, uncached := c.IsCached("lint", []string{testFile}, hookHash)
	if len(cached) != 0 {
		t.Error("modified file should not be cached")
	}
	if len(uncached) != 1 {
		t.Error("modified file should be uncached")
	}
}

func TestComputeHookConfigHash_AndMissingFile(t *testing.T) {
	c := New(t.TempDir())
	h1 := ComputeHookConfigHash(config.Hook{
		Name:    "lint",
		Tool:    "eslint",
		Args:    []string{"."},
		FixArgs: []string{"--fix", "."},
		Env:     map[string]string{"A": "1", "B": "2"},
	}, false)
	h2 := ComputeHookConfigHash(config.Hook{
		Name:    "lint",
		Tool:    "eslint",
		Args:    []string{"."},
		FixArgs: []string{"--fix", "."},
		Env:     map[string]string{"B": "2", "A": "1"},
	}, true)
	if h1 == h2 {
		t.Error("fix=true should produce a different hash")
	}

	missing := filepath.Join(t.TempDir(), "does-not-exist.go")
	if err := c.MarkPassed("lint", []string{missing}, h1); err != nil {
		t.Fatalf("MarkPassed should skip missing files cleanly: %v", err)
	}
	if err := c.Invalidate("lint", []string{missing}, h1); err != nil {
		t.Fatalf("Invalidate should skip missing files cleanly: %v", err)
	}
	cached, uncached := c.IsCached("lint", []string{missing}, h1)
	if len(cached) != 0 || len(uncached) != 1 {
		t.Errorf("expected missing file to be uncached, got cached=%d uncached=%d", len(cached), len(uncached))
	}
}
