package executor

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ashavijit/hookrunner/internal/config"
	"github.com/ashavijit/hookrunner/internal/policy"
	"github.com/ashavijit/hookrunner/internal/tool"
)

func execCommand(name string, args ...string) error {
	return exec.Command(name, args...).Run()
}

func TestNew(t *testing.T) {
	cfg := &config.Config{}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, "/tmp/work")

	if exec == nil {
		t.Fatal("executor should not be nil")
	}

	if exec.opts.FailFast != true {
		t.Error("default FailFast should be true")
	}
}

func TestSetOptions(t *testing.T) {
	cfg := &config.Config{}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, "/tmp/work")

	opts := Options{
		Verbose:   true,
		Quiet:     false,
		Fix:       true,
		FailFast:  false,
		UseCache:  true,
		SkipHooks: []string{"lint"},
	}
	exec.SetOptions(opts)

	if exec.opts.Verbose != true {
		t.Error("Verbose should be true")
	}

	if exec.opts.Fix != true {
		t.Error("Fix should be true")
	}

	if exec.opts.UseCache != true {
		t.Error("UseCache should be true")
	}
}

func TestRun_NoHooks(t *testing.T) {
	cfg := &config.Config{}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, "/tmp/work")

	results := exec.Run("pre-commit", nil, false)

	if results != nil {
		t.Error("expected nil results for no hooks")
	}
}

func TestRun_WithCycleDetection(t *testing.T) {
	cfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "a", Tool: "echo", After: "b"},
				{Name: "b", Tool: "echo", After: "a"},
			},
		},
	}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, "/tmp/work")

	results := exec.Run("pre-commit", []string{"test.go"}, false)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Success {
		t.Error("expected failure due to cycle")
	}
}

func TestRun_DryRun(t *testing.T) {
	cfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "test", Tool: "echo", Args: []string{"hello"}},
			},
		},
	}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, t.TempDir())
	exec.SetOptions(Options{DryRun: true, Quiet: true})

	results := exec.Run("pre-commit", []string{"test.go"}, true)

	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
}

func TestCheckPolicies_NilPolicies(t *testing.T) {
	cfg := &config.Config{}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, "/tmp/work")

	result := exec.CheckPolicies([]string{"a.go"}, "msg")

	if result != nil {
		t.Error("expected nil result for nil policies")
	}
}

func TestCheckPolicies_WithPolicies(t *testing.T) {
	cfg := &config.Config{
		Policies: &config.Policies{
			Type: "raw",
			LocalPolicies: []config.LocalPolicy{
				{
					Name:    "max-files",
					Version: "local",
					Rules: config.PolicyRules{
						MaxFilesChanged: 2,
					},
				},
			},
		},
	}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, t.TempDir())

	files := []string{"a.go", "b.go", "c.go"}
	result := exec.CheckPolicies(files, "msg")

	if result == nil {
		t.Fatal("expected non-nil result")
	}

	if result.Passed {
		t.Error("expected policy to fail")
	}
}

func TestHasFailure(t *testing.T) {
	results := []Result{
		{Name: "a", Success: true},
		{Name: "b", Success: true},
	}

	if HasFailure(results) {
		t.Error("should not have failure")
	}

	results = []Result{
		{Name: "a", Success: true},
		{Name: "b", Success: false},
	}

	if !HasFailure(results) {
		t.Error("should have failure")
	}
}

func TestHasFailure_Skipped(t *testing.T) {
	results := []Result{
		{Name: "a", Success: true},
		{Name: "b", Success: false, Skipped: true},
	}

	if HasFailure(results) {
		t.Error("skipped failures should not count")
	}
}

func TestParseSkipEnv(t *testing.T) {
	_ = os.Setenv("SKIP", "lint,test")
	result := ParseSkipEnv()
	if len(result) != 2 {
		t.Errorf("expected 2 items, got %d", len(result))
	}
	_ = os.Unsetenv("SKIP")
}

func TestParseSkipEnv_Empty(t *testing.T) {
	_ = os.Unsetenv("SKIP")
	result := ParseSkipEnv()
	if result != nil {
		t.Error("expected nil for empty SKIP env")
	}
}

func TestPrintResults_Quiet(t *testing.T) {
	results := []Result{
		{Name: "test", Success: true},
	}
	PrintResults(results, false, true)
}

func TestPrintResults_Verbose(t *testing.T) {
	results := []Result{
		{Name: "pass", Success: true, Duration: time.Millisecond * 100, Output: "output"},
		{Name: "fail", Success: false, Duration: time.Millisecond * 200, Output: "error"},
		{Name: "skip", Success: true, Skipped: true, Duration: time.Millisecond * 50},
	}
	PrintResults(results, true, false)
}

func TestPrintPolicyResult_Nil(t *testing.T) {
	PrintPolicyResult(nil, false)
}

func TestClearCache(t *testing.T) {
	cfg := &config.Config{}
	toolMgr := tool.NewManager("/tmp/cache")
	exec := New(cfg, toolMgr, t.TempDir())

	err := exec.ClearCache()
	if err != nil {
		t.Errorf("ClearCache failed: %v", err)
	}
}

func TestResult_Fields(t *testing.T) {
	r := Result{
		Name:     "test",
		Success:  true,
		Skipped:  false,
		Duration: time.Second,
		Output:   "output",
		Error:    nil,
	}

	if r.Name != "test" {
		t.Error("Name mismatch")
	}
	if !r.Success {
		t.Error("Success should be true")
	}
	if r.Skipped {
		t.Error("Skipped should be false")
	}
}

func TestOptions_Fields(t *testing.T) {
	o := Options{
		Verbose:    true,
		Quiet:      false,
		Fix:        true,
		FailFast:   true,
		DryRun:     true,
		JSONOutput: true,
		NoColor:    true,
		UseCache:   true,
		SkipHooks:  []string{"a", "b"},
		CommitMsg:  "test",
	}

	if !o.Verbose {
		t.Error("Verbose should be true")
	}
	if !o.UseCache {
		t.Error("UseCache should be true")
	}
}

func TestPlaceholderAndPassEnv(t *testing.T) {
	t.Setenv("HOOKRUNNER_SECRET_TEST", "should_not_leak")
	t.Setenv("HOOKRUNNER_ALLOWED_TEST", "allowed_val")

	cfg := &config.Config{}
	exec := New(cfg, tool.NewManager(t.TempDir()), t.TempDir())

	env := exec.buildEnv(config.Hook{
		PassEnv: []string{"HOOKRUNNER_ALLOWED_TEST"},
		Env:     map[string]string{"CUSTOM": "1"},
	})

	var hasAllowed, hasSecret, hasCustom bool
	for _, e := range env {
		if e == "HOOKRUNNER_ALLOWED_TEST=allowed_val" {
			hasAllowed = true
		}
		if e == "HOOKRUNNER_SECRET_TEST=should_not_leak" {
			hasSecret = true
		}
		if e == "CUSTOM=1" {
			hasCustom = true
		}
	}
	if !hasAllowed || !hasCustom || hasSecret {
		t.Errorf("unexpected env filtering: hasAllowed=%v hasCustom=%v hasSecret=%v", hasAllowed, hasCustom, hasSecret)
	}

	args := expandPlaceholdersInArgs([]string{"check", "{staged_files}", "{1}"}, []string{"a.go", "b.go"}, []string{"a.go", "b.go", "c.go"}, []string{"msg.txt"})
	if len(args) != 4 || args[1] != "a.go" || args[2] != "b.go" || args[3] != "msg.txt" {
		t.Errorf("unexpected expanded args: %v", args)
	}
}

func TestMatchGlob_Recursive(t *testing.T) {
	if !MatchGlob("*.go", "pkg/a.go") {
		t.Error("basename glob should match")
	}
	if !MatchGlob("src/**/*.ts", "src/a/b/c.ts") {
		t.Error("recursive ** glob should match")
	}
	if MatchGlob("src/**/*.ts", "other/a.ts") {
		t.Error("recursive ** glob should not match other dir")
	}
}

func TestRun_ExecutesRunScriptToolRootPipedAndCache(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "frontend")
	scriptsDir := filepath.Join(dir, ".hooks")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(scriptsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "app.ts"), []byte("const x = 1;"), 0600); err != nil {
		t.Fatal(err)
	}
	//nolint:gosec // G306: test script must be executable
	if err := os.WriteFile(filepath.Join(scriptsDir, "ok.sh"), []byte("#!/bin/sh\necho script-ok\n"), 0755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{
					Name: "run-root",
					Run:  "echo {staged_files}",
					Root: "frontend",
					Glob: "frontend/**/*.ts",
				},
				{
					Name:   "script-hook",
					Script: "ok.sh",
					Piped:  true,
				},
				{
					Name:     "files-cmd-hook",
					FilesCmd: "echo app.ts",
					Root:     "frontend",
					Run:      "echo {files}",
				},
				{
					Name: "skip-ci",
					Run:  "echo skipped",
					Skip: "HOOKRUNNER_TEST_SKIP",
				},
			},
		},
	}

	t.Setenv("HOOKRUNNER_TEST_SKIP", "1")
	exec := New(cfg, tool.NewManager(t.TempDir()), dir)
	exec.SetOptions(Options{Verbose: true, UseCache: true, FailFast: true})

	results := exec.Run("pre-commit", []string{"frontend/app.ts"}, false)
	if len(results) != 4 {
		t.Fatalf("expected 4 results, got %d", len(results))
	}
	if HasFailure(results) {
		t.Fatalf("unexpected failure in results: %+v", results)
	}
	if !results[3].Skipped {
		t.Error("expected skip-ci hook to be skipped")
	}

	// Second run hits cache for run-root
	results2 := exec.Run("pre-commit", []string{"frontend/app.ts"}, false)
	if !results2[0].Skipped {
		t.Errorf("expected cached hit on second run, got %+v", results2[0])
	}

	// JSON output
	if err := PrintResultsJSON(results, nil); err != nil {
		t.Fatalf("PrintResultsJSON failed: %v", err)
	}
}

func TestCheckPolicies_EnforceHooksAndLua(t *testing.T) {
	dir := t.TempDir()
	luaPath := filepath.Join(dir, "p.lua")
	if err := os.WriteFile(luaPath, []byte(`block("lua violation", "a.go")`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {{Name: "fmt", Run: "echo ok"}},
		},
		Policies: &config.Policies{
			Type:       "raw",
			LuaScripts: []string{"p.lua"},
			LocalPolicies: []config.LocalPolicy{{
				Name: "enforce",
				Rules: config.PolicyRules{
					EnforceHooks:     []string{"missing-hook"},
					MaxParallelHooks: 2,
				},
			}},
		},
	}
	exec := New(cfg, tool.NewManager(t.TempDir()), dir)
	res := exec.CheckPolicies([]string{}, "")
	if res == nil || res.Passed || len(res.Violations) < 2 {
		t.Fatalf("expected lua + enforce_hooks violations, got %+v", res)
	}
	PrintPolicyResult(res, false)
}

func TestRun_TimeoutFailureConditionsAndStageFixed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{
		ExcludeTags: []string{"excluded"},
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "tag-skip", Run: "echo x", Tags: []string{"excluded"}},
				{Name: "only-skip", Run: "echo x", Only: "NONEXISTENT_ONLY_ENV"},
				{Name: "ci-skip", Run: "echo x", Skip: "ci"},
				{Name: "fail-cmd", Run: "exit 1", FailFast: true},
				{Name: "timeout-cmd", Run: "sleep 2", Timeout: "50ms"},
			},
		},
	}

	t.Setenv("CI", "true")
	exec := New(cfg, tool.NewManager(t.TempDir()), dir)
	exec.SetOptions(Options{FailFast: false, UseCache: true, OnlyHooks: []string{"tag-skip", "only-skip", "ci-skip", "fail-cmd", "timeout-cmd"}})
	results := exec.Run("pre-commit", []string{"a.go"}, false)
	if len(results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(results))
	}
	byName := make(map[string]Result, len(results))
	for _, r := range results {
		byName[r.Name] = r
	}
	if !byName["tag-skip"].Skipped || !byName["only-skip"].Skipped || !byName["ci-skip"].Skipped {
		t.Errorf("expected tag-skip, only-skip, ci-skip to be skipped: %+v", byName)
	}
	if byName["fail-cmd"].Success || byName["timeout-cmd"].Success {
		t.Errorf("expected fail-cmd and timeout-cmd to fail: %+v", byName)
	}

	// Force + MaxParallelHooks + HookTimeBudgetMs
	exec.effectiveRules = &policy.PolicyRules{
		MaxParallelHooks: 1,
		HookTimeBudgetMs: map[string]int{"slow-budget": 1},
	}
	exec.SetOptions(Options{Force: true})
	budgetRes := exec.Run("pre-commit", []string{"a.go"}, true)
	if len(budgetRes) == 0 {
		t.Fatal("expected results")
	}
	budgetCfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {{Name: "slow-budget", Run: "sleep 0.05"}},
		},
	}
	exec2 := New(budgetCfg, tool.NewManager(t.TempDir()), dir)
	exec2.effectiveRules = &policy.PolicyRules{HookTimeBudgetMs: map[string]int{"slow-budget": 1}}
	res2 := exec2.Run("pre-commit", []string{"a.go"}, true)
	if res2[0].Success {
		t.Errorf("expected budget exceeded failure, got %+v", res2[0])
	}

	// DryRun with skipped & no-matching-files
	exec.SetOptions(Options{DryRun: true})
	_ = exec.Run("pre-commit", []string{"b.py"}, false)

	// Invalid hook (no tool/run/script), missing tool, placeholder {1}/{2}/{all_files}, invalid filter regex
	edgeCfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "empty"},
				{Name: "missing-tool", Tool: "nonexistent-tool-xyz-999"},
				{Name: "bad-regex", Run: "echo ok", Files: "["},
				{Name: "exclude-all", Run: "echo ok", Exclude: "\\.go$"},
				{Name: "placeholders", Run: "echo {1} {2} {all_files}"},
				{Name: "interactive", Run: "true", Interactive: true},
			},
		},
	}
	exec3 := New(edgeCfg, tool.NewManager(t.TempDir()), dir)
	exec3.SetOptions(Options{FailFast: false, HookArgs: []string{"arg1", "arg2"}})
	res3 := exec3.Run("pre-commit", []string{"a.go"}, false)
	if len(res3) != 6 {
		t.Fatalf("expected 6 results, got %d", len(res3))
	}
	cmdStr := expandPlaceholdersInCommand("cmd {1} {2} {3} {all_files}", []string{"a.go"}, []string{"a.go", "b.go"}, []string{"x", "y"})
	if cmdStr == "" {
		t.Error("expected expanded command")
	}

	// Single-star path glob and evalCondition merge/rebase
	if !MatchGlob("src/*.ts", "src/a.ts") || MatchGlob("src/*.ts", "src/a/b.ts") {
		t.Error("unexpected single-star path glob result")
	}
	_ = evalCondition("merge,rebase")

	// StageFixed in a real temp git repo
	gitDir := t.TempDir()
	t.Chdir(gitDir)
	for _, a := range [][]string{{"init"}, {"config", "user.email", "a@b.c"}, {"config", "user.name", "A"}} {
		if err := execCommand("git", a...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, "f.txt"), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := execCommand("git", "add", "f.txt"); err != nil {
		t.Fatal(err)
	}
	if err := execCommand("git", "commit", "-m", "init"); err != nil {
		t.Fatal(err)
	}
	sfCfg := &config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {{Name: "fix", Run: "echo 2 > f.txt", StageFixed: true}},
		},
	}
	sfExec := New(sfCfg, tool.NewManager(t.TempDir()), gitDir)
	sfExec.SetOptions(Options{Fix: true})
	sfRes := sfExec.Run("pre-commit", []string{"f.txt"}, false)
	if len(sfRes) != 1 || !sfRes[0].Success {
		t.Errorf("expected StageFixed hook to succeed: %+v", sfRes)
	}

	// Stdin forwarding & Script error & tool-with-args
	stdinExec := New(&config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "stdin-cat", Run: "cat"},
				{Name: "missing-script", Script: "nonexistent.sh"},
			},
		},
	}, tool.NewManager(t.TempDir()), gitDir)
	stdinExec.SetOptions(Options{Stdin: strings.NewReader("hello-stdin"), FailFast: false})
	stdinRes := stdinExec.Run("pre-commit", []string{"f.txt"}, true)
	if len(stdinRes) != 2 {
		t.Fatalf("expected 2 results, got %d", len(stdinRes))
	}

	// evalCondition with "0" and "false"
	t.Setenv("HOOKRUNNER_COND_ZERO", "0")
	if evalCondition("HOOKRUNNER_COND_ZERO") {
		t.Error("expected evalCondition false for '0'")
	}
	if !MatchGlob("src/**", "src/a/b.go") {
		t.Error("expected trailing ** glob to match")
	}

	// files_cmd failure & Root with no matching files
	failCmdExec := New(&config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "bad-files-cmd", FilesCmd: "exit 1", Run: "echo ok"},
				{Name: "wrong-root", Root: "other", Run: "echo ok"},
			},
		},
	}, tool.NewManager(t.TempDir()), gitDir)
	failCmdRes := failCmdExec.Run("pre-commit", []string{"f.txt"}, false)
	if len(failCmdRes) != 2 {
		t.Fatalf("expected 2 results, got %d", len(failCmdRes))
	}

	// Workspace skipping & ConfirmStage prompt
	wsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wsDir, "svc/a"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "go.work"), []byte("use ./svc/a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	wsExec := New(&config.Config{
		Hooks: map[string][]config.Hook{
			"pre-commit": {
				{Name: "ws-skip", Run: "echo ok", Workspace: true},
				{Name: "prompt-stage", Run: "echo ok", StageFixed: true, StageFixedMode: "prompt"},
			},
		},
	}, tool.NewManager(t.TempDir()), wsDir)
	wsExec.SetOptions(Options{
		Fix:          true,
		FailFast:     false,
		ConfirmStage: func(files []string) bool { return false },
	})
	wsRes := wsExec.Run("pre-commit", []string{"README.md"}, false)
	if len(wsRes) != 2 || !wsRes[1].Skipped {
		t.Errorf("expected ws-skip to be skipped, got %+v", wsRes)
	}
}
