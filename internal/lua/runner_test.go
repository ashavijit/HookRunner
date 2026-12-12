package lua

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewRunner(t *testing.T) {
	r := NewRunner("/tmp/work")
	if r == nil {
		t.Fatal("runner should not be nil")
	}
	if r.workDir != "/tmp/work" {
		t.Errorf("expected /tmp/work, got %s", r.workDir)
	}
}

func TestRunPolicy_PassingScript(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "pass.lua")
	if err := os.WriteFile(scriptPath, []byte(`
function check(file, content)
	return true, ""
end
`), 0600); err != nil {
		t.Fatal(err)
	}

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	results, err := r.RunPolicy(scriptPath, []string{"test.go"})
	if err != nil {
		t.Fatalf("RunPolicy failed: %v", err)
	}

	if len(results) != 0 {
		t.Errorf("expected 0 violations, got %d", len(results))
	}
}

func TestRunPolicy_FailingScript(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "fail.lua")
	if err := os.WriteFile(scriptPath, []byte(`
function check(file, content)
	return false, "test violation"
end
`), 0600); err != nil {
		t.Fatal(err)
	}

	testFile := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(testFile, []byte("package main"), 0600); err != nil {
		t.Fatal(err)
	}

	results, err := r.RunPolicy(scriptPath, []string{"test.go"})
	if err != nil {
		t.Fatalf("RunPolicy failed: %v", err)
	}

	if len(results) != 1 {
		t.Errorf("expected 1 violation, got %d", len(results))
	}
	if results[0].Message != "test violation" {
		t.Errorf("expected 'test violation', got '%s'", results[0].Message)
	}
}

func TestRunPolicy_BlockFunction(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "block.lua")
	if err := os.WriteFile(scriptPath, []byte(`block("blocked message", "file.go")`), 0600); err != nil {
		t.Fatal(err)
	}

	results, err := r.RunPolicy(scriptPath, []string{})
	if err != nil {
		t.Fatalf("RunPolicy failed: %v", err)
	}

	if len(results) != 1 {
		t.Errorf("expected 1 violation, got %d", len(results))
	}
	if results[0].Message != "blocked message" {
		t.Errorf("expected 'blocked message', got '%s'", results[0].Message)
	}
}

func TestRunPolicy_InvalidScript(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "invalid.lua")
	if err := os.WriteFile(scriptPath, []byte(`invalid lua syntax !!!`), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := r.RunPolicy(scriptPath, []string{})
	if err == nil {
		t.Error("expected error for invalid script")
	}
}

func TestRunPolicy_NonExistentScript(t *testing.T) {
	r := NewRunner("/tmp")
	_, err := r.RunPolicy("/nonexistent.lua", []string{})
	if err == nil {
		t.Error("expected error for non-existent script")
	}
}

func TestRunScript_Simple(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "simple.lua")
	if err := os.WriteFile(scriptPath, []byte(`local x = 1 + 1`), 0600); err != nil {
		t.Fatal(err)
	}

	err := r.RunScript(scriptPath)
	if err != nil {
		t.Errorf("RunScript failed: %v", err)
	}
}

func TestRunScript_Invalid(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	scriptPath := filepath.Join(tmpDir, "bad.lua")
	if err := os.WriteFile(scriptPath, []byte(`syntax error !!!`), 0600); err != nil {
		t.Fatal(err)
	}

	err := r.RunScript(scriptPath)
	if err == nil {
		t.Error("expected error for invalid script")
	}
}

func TestRunPolicy_SandboxBlocksOSAndPathTraversal(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	osScript := filepath.Join(tmpDir, "os_exec.lua")
	if err := os.WriteFile(osScript, []byte(`os.execute("echo pwned")`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RunPolicy(osScript, []string{}); err == nil {
		t.Error("expected sandbox to block os.execute")
	}

	travScript := filepath.Join(tmpDir, "trav.lua")
	if err := os.WriteFile(travScript, []byte(`
local content, err = read_file("../../etc/passwd")
if content ~= nil then
	block("should not read outside workdir", "")
end
if err == nil then
	block("expected error for traversal", "")
end
`), 0600); err != nil {
		t.Fatal(err)
	}
	results, err := r.RunPolicy(travScript, []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 violations, got %+v", results)
	}
}

func TestRunPolicy_ReadFileMatchPassAndRunScriptPrint(t *testing.T) {
	tmpDir := t.TempDir()
	r := NewRunner(tmpDir)

	if err := os.WriteFile(filepath.Join(tmpDir, "hello.txt"), []byte("world"), 0600); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(tmpDir, "helpers.lua")
	script := `
local data, err = read_file("hello.txt")
if data ~= "world" then
	block("unexpected content", "hello.txt")
end
if not match("hello.txt", "*.txt") then
	block("match failed", "hello.txt")
end
pass()
`
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	results, err := r.RunPolicy(scriptPath, []string{"hello.txt"})
	if err != nil || len(results) != 0 {
		t.Fatalf("expected 0 violations, got err=%v results=%+v", err, results)
	}

	printScript := filepath.Join(tmpDir, "print.lua")
	if err := os.WriteFile(printScript, []byte(`print("hello from lua")`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := r.RunScript(printScript); err != nil {
		t.Fatalf("RunScript print failed: %v", err)
	}
}
