package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRootCmd(t *testing.T) {
	if rootCmd == nil {
		t.Fatal("rootCmd should not be nil")
	}
	if rootCmd.Use != "hookrunner" {
		t.Errorf("expected 'hookrunner', got '%s'", rootCmd.Use)
	}
}

func TestVersionCmd(t *testing.T) {
	if versionCmd == nil {
		t.Fatal("versionCmd should not be nil")
	}
	if versionCmd.Use != "version" {
		t.Errorf("expected 'version', got '%s'", versionCmd.Use)
	}
}

func TestPresetsCmd(t *testing.T) {
	if presetsCmd == nil {
		t.Fatal("presetsCmd should not be nil")
	}
}

func TestPolicyCmd(t *testing.T) {
	if policyCmd == nil {
		t.Fatal("policyCmd should not be nil")
	}
	if len(policyCmd.Commands()) != 3 {
		t.Errorf("expected 3 subcommands, got %d", len(policyCmd.Commands()))
	}
}

func TestCacheCmd(t *testing.T) {
	if cacheCmd == nil {
		t.Fatal("cacheCmd should not be nil")
	}
}

func TestRunCmdFlags(t *testing.T) {
	flags := runCmd.Flags()

	if flags.Lookup("all-files") == nil {
		t.Error("missing --all-files flag")
	}
	if flags.Lookup("verbose") == nil {
		t.Error("missing --verbose flag")
	}
	if flags.Lookup("quiet") == nil {
		t.Error("missing --quiet flag")
	}
	if flags.Lookup("fix") == nil {
		t.Error("missing --fix flag")
	}
	if flags.Lookup("dry-run") == nil {
		t.Error("missing --dry-run flag")
	}
	if flags.Lookup("cached") == nil {
		t.Error("missing --cached flag")
	}
	if flags.Lookup("clean-room") == nil {
		t.Error("missing --clean-room flag")
	}
}

func TestInitCmdFlags(t *testing.T) {
	flags := initCmd.Flags()

	if flags.Lookup("lang") == nil {
		t.Error("missing --lang flag")
	}
}

func TestPromptConfirm(t *testing.T) {
	result := promptConfirm("test")
	if result {
		t.Error("promptConfirm should return false without input")
	}
}

func TestExecute(t *testing.T) {
	oldArgs := rootCmd.Args
	rootCmd.SetArgs([]string{"--help"})
	err := Execute()
	if err != nil {
		t.Logf("Execute returned: %v", err)
	}
	rootCmd.Args = oldArgs
}

func setupCLITestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.21\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "add", "go.mod", "main.go").CombinedOutput(); err != nil {
		t.Fatalf("git add failed: %v\n%s", err, string(out))
	}
	if out, err := exec.Command("git", "commit", "-m", "feat: init").CombinedOutput(); err != nil {
		t.Fatalf("git commit failed: %v\n%s", err, string(out))
	}
	return dir
}

func TestCLI_WorkflowEndToEnd(t *testing.T) {
	dir := setupCLITestRepo(t)

	// init --lang go
	language = "go"
	if err := runInit(initCmd, nil); err != nil {
		t.Fatalf("runInit failed: %v", err)
	}
	language = ""

	// validate
	if err := runValidate(validateCmd, nil); err != nil {
		t.Fatalf("runValidate failed: %v", err)
	}

	// list & doctor & presets
	if err := runList(listCmd, nil); err != nil {
		t.Fatalf("runList failed: %v", err)
	}
	if err := runDoctor(doctorCmd, nil); err != nil {
		t.Fatalf("runDoctor failed: %v", err)
	}
	runPresets(presetsCmd, nil)

	// install & uninstall
	if err := runInstall(installCmd, nil); err != nil {
		t.Fatalf("runInstall failed: %v", err)
	}
	if err := runUninstall(uninstallCmd, nil); err != nil {
		t.Fatalf("runUninstall failed: %v", err)
	}

	// policy list, clear-cache & cache clear
	if err := runPolicyList(policyListCmd, nil); err != nil {
		t.Fatalf("runPolicyList failed: %v", err)
	}
	if err := runPolicyClearCache(policyClearCmd, nil); err != nil {
		t.Fatalf("runPolicyClearCache failed: %v", err)
	}
	if err := runCacheClear(cacheClearCmd, nil); err != nil {
		t.Fatalf("runCacheClear failed: %v", err)
	}

	// run pre-commit --all-files --json
	allFiles = true
	jsonOutput = true
	defer func() {
		allFiles = false
		jsonOutput = false
	}()
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Fatalf("runHook failed: %v", err)
	}

	// HOOKRUNNER=0 kill switch
	t.Setenv("HOOKRUNNER", "0")
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Fatalf("runHook with HOOKRUNNER=0 failed: %v", err)
	}

	// run-cmd
	if err := runDirectCmd(runCmdCmd, []string{"go", "version"}); err != nil {
		t.Fatalf("runDirectCmd failed: %v", err)
	}

	// migrate in a fresh dir with lefthook.yml
	migDir := t.TempDir()
	t.Chdir(migDir)
	if err := os.WriteFile(filepath.Join(migDir, "lefthook.yml"), []byte("pre-commit:\n  commands:\n    echo:\n      run: echo hi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runMigrate(migrateCmd, nil); err != nil {
		t.Fatalf("runMigrate failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(migDir, "hooks.yaml")); err != nil {
		t.Fatalf("expected migrated hooks.yaml: %v", err)
	}
	t.Chdir(dir)
}

func TestCLI_EdgeCasesAndCompletion(t *testing.T) {
	dir := setupCLITestRepo(t)

	// init default config
	language = ""
	if err := runInit(initCmd, nil); err != nil {
		t.Fatalf("runInit default failed: %v", err)
	}
	// second init fails
	if err := runInit(initCmd, nil); err == nil {
		t.Error("expected error when hooks.yaml already exists")
	}

	// Write config with cycle + invalid regex + missing tool + commit_message policy
	badCfg := `
policies:
  type: raw
  localPolicies:
    - name: msg
      rules:
        commit_message:
          regex: "^feat:"
          error: "must start with feat:"
hooks:
  pre-commit:
    - name: a
      run: echo a
      after: b
    - name: b
      run: echo b
      after: a
    - name: bad-re
      tool: nonexistent-tool-xyz
      files: "["
      exclude: "["
      timeout: "invalid"
      depends_on: ["missing-dep"]
  commit-msg:
    - name: msg-hook
      run: echo ok
`
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(badCfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runValidate(validateCmd, nil); err == nil {
		t.Error("expected runValidate to return ExitError")
	} else if err.Error() != "validation failed" {
		t.Errorf("unexpected error: %v", err)
	}

	// commit-msg policy failure via runHook
	msgFile := filepath.Join(dir, "COMMIT_EDITMSG")
	if err := os.WriteFile(msgFile, []byte("bad message"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runHook(runCmd, []string{"commit-msg", msgFile}); err == nil {
		t.Error("expected policy failure for bad commit message")
	}
	if err := os.WriteFile(msgFile, []byte("feat: good"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runHook(runCmd, []string{"commit-msg", msgFile}); err != nil {
		t.Fatalf("expected commit-msg to pass: %v", err)
	}

	// runHook pre-push & clean-room --yes
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n  pre-push:\n    - name: push-ok\n      run: echo push\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runHook(runCmd, []string{"pre-push"}); err != nil {
		t.Fatalf("pre-push runHook failed: %v", err)
	}
	cleanRoom = true
	assumeYes = true
	allFiles = true
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Fatalf("clean-room runHook failed: %v", err)
	}
	cleanRoom = false
	assumeYes = false
	allFiles = false

	// policy list & fetch (no remote policies)
	if err := runPolicyList(policyListCmd, nil); err != nil {
		t.Fatalf("runPolicyList failed: %v", err)
	}
	if err := runPolicyFetch(policyFetchCmd, nil); err != nil {
		t.Fatalf("runPolicyFetch failed: %v", err)
	}

	// setup-completion with temp HOME
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, sh := range []string{"bash", "zsh", "fish"} {
		if err := runSetupCompletion(setupCompletionCmd, []string{sh}); err != nil {
			t.Errorf("runSetupCompletion(%s) failed: %v", sh, err)
		}
	}
	if err := runSetupCompletion(setupCompletionCmd, []string{"unknown-shell"}); err == nil {
		t.Error("expected error for unsupported shell")
	}
	if err := runSetupCompletion(setupCompletionCmd, []string{"powershell"}); err != nil {
		t.Logf("powershell completion returned: %v", err)
	}
	_ = identifyShell()

	// ExitError.Error()
	ee := &ExitError{Code: 1, Message: "boom"}
	if ee.Error() != "boom" {
		t.Errorf("unexpected ExitError.Error(): %s", ee.Error())
	}

	// Non-git / no-config paths for doctor, validate, init unknown lang, migrate error
	emptyDir := t.TempDir()
	t.Chdir(emptyDir)
	_ = runDoctor(doctorCmd, nil)     //nolint:errcheck // best-effort diagnostic in non-git dir
	_ = runValidate(validateCmd, nil) //nolint:errcheck // expected diagnostic output
	language = "unknownlang"
	if err := runInit(initCmd, nil); err == nil {
		t.Error("expected error for unknown language")
	}
	language = ""
	if err := runMigrate(migrateCmd, nil); err == nil {
		t.Error("expected error when nothing to migrate")
	}

	// Back to git repo: no staged files, failing hook, policy fail with --json, stash during pre-commit
	t.Chdir(dir)
	cfgWithToolsAndFail := `
tools:
  go:
    version: "1.21"
policies:
  type: raw
  localPolicies:
    - name: max
      rules:
        max_files_changed: 1
hooks:
  pre-commit:
    - name: fail
      run: exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(cfgWithToolsAndFail), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runList(listCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := runValidate(validateCmd, nil); err != nil {
		t.Fatal(err)
	}

	// No staged files
	allFiles = false
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Fatalf("expected nil with no staged files: %v", err)
	}

	// Stage 2 files -> policy fail with --json
	if err := os.WriteFile(filepath.Join(dir, "f1.txt"), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f2.txt"), []byte("2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "add", "f1.txt", "f2.txt").Run(); err != nil {
		t.Fatal(err)
	}
	// Also create unstaged file to exercise autostash in runHook
	if err := os.WriteFile(filepath.Join(dir, "unstaged.txt"), []byte("u"), 0600); err != nil {
		t.Fatal(err)
	}
	jsonOutput = true
	if err := runHook(runCmd, []string{"pre-commit"}); err == nil {
		t.Error("expected policy failure")
	}
	jsonOutput = false

	// Failing hook with --cached --verbose
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: fail\n      run: exit 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	useCache = true
	verbose = true
	if err := runHook(runCmd, []string{"pre-commit"}); err == nil {
		t.Error("expected hook failure ExitError")
	}
	useCache = false
	verbose = false

	// Remote policy list & fetch error paths
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("policies:\n  type: raw\n  policies:\n    - url: https://127.0.0.1:1/p.yaml\n  localPolicies:\n    - name: lp\n      rules:\n        max_files_changed: 5\nhooks: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runPolicyList(policyListCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := runPolicyFetch(policyFetchCmd, nil); err == nil {
		t.Error("expected runPolicyFetch error for unreachable remote")
	}
	// Install with 0 hooks
	if err := runInstall(installCmd, nil); err != nil {
		t.Fatal(err)
	}
	// Completion idempotency & SHELL=""
	t.Setenv("SHELL", "")
	_ = identifyShell()
	if err := setupBash(); err != nil {
		t.Fatal(err)
	}

	// runHook with --dry-run, --no-color, --only, --skip, cleanRoom prompt abort, and missing hook type
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dryRun = true
	noColor = true
	allFiles = true
	onlyFlags = []string{"ok"}
	skipFlags = []string{"other"}
	_ = runHook(runCmd, []string{"pre-commit"}) //nolint:errcheck // dry-run exercise
	dryRun = false
	noColor = false
	onlyFlags = nil
	skipFlags = nil

	cleanRoom = true
	assumeYes = false
	_ = runHook(runCmd, []string{"pre-commit"}) //nolint:errcheck // aborts on promptConfirm without stdin
	cleanRoom = false
	allFiles = false

	if err := runHook(runCmd, []string{"nonexistent-hook-type"}); err == nil {
		t.Error("expected error for unconfigured hook type")
	}

	// Non-git dir for install/uninstall/runDirectCmd error
	t.Chdir(emptyDir)
	if err := runInstall(installCmd, nil); err == nil {
		t.Error("expected runInstall error outside git repo")
	}
	if err := runUninstall(uninstallCmd, nil); err == nil {
		t.Error("expected runUninstall error outside git repo")
	}
	if err := runDirectCmd(runCmdCmd, []string{"nonexistent-tool-xyz-999"}); err == nil {
		t.Error("expected runDirectCmd error for missing tool")
	}
	if err := runList(listCmd, nil); err == nil {
		t.Error("expected runList error without config")
	}
	if err := runPolicyList(policyListCmd, nil); err == nil {
		t.Error("expected runPolicyList error without config")
	}
	if err := runPolicyFetch(policyFetchCmd, nil); err == nil {
		t.Error("expected runPolicyFetch error without config")
	}

	// Migrate already exists error
	t.Chdir(dir)
	if err := runMigrate(migrateCmd, nil); err == nil {
		t.Error("expected runMigrate error when hooks.yaml exists")
	}
	// Validate with warning only (missing tool)
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: warn-tool\n      tool: nonexistent-tool-xyz-999\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runValidate(validateCmd, nil); err != nil {
		t.Errorf("validate with warning only should pass: %v", err)
	}
	// Validate with 0 hooks warning
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runValidate(validateCmd, nil); err != nil {
		t.Errorf("validate with 0 hooks should warn and pass: %v", err)
	}
	// runCacheClear & runPolicyClearCache & Execute version
	if err := runCacheClear(cacheClearCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := runPolicyClearCache(policyClearCmd, nil); err != nil {
		t.Fatal(err)
	}
	rootCmd.SetArgs([]string{"version"})
	if err := Execute(); err != nil {
		t.Fatal(err)
	}
	// runHook with --fix and --no-fail-fast
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: ok\n      tool: go\n      args: [version]\n      fix_args: [version]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fix = true
	noFailFast = true
	allFiles = true
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Fatal(err)
	}
	fix = false
	noFailFast = false
	allFiles = false

	// promptConfirm "y\n" via pipe
	r, w, err := os.Pipe()
	if err == nil {
		origStdin := os.Stdin
		os.Stdin = r
		if _, writeErr := w.WriteString("y\n"); writeErr != nil {
			t.Fatal(writeErr)
		}
		_ = w.Close()
		if !promptConfirm("confirm?") {
			t.Error("expected promptConfirm to return true for 'y'")
		}
		os.Stdin = origStdin
		_ = r.Close()
	}

	// runList with after dependency & runValidate with empty hook name
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: a\n      run: echo a\n    - name: b\n      run: echo b\n      after: a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runList(listCmd, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - tool: go\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runValidate(validateCmd, nil); err == nil {
		t.Error("expected validation error for missing hook name")
	}

	// Re-run zsh/fish/powershell completion to cover existing profile / idempotency branches
	if err := setupZsh(); err != nil {
		t.Fatal(err)
	}
	if err := setupFish(); err != nil {
		t.Fatal(err)
	}
	if err := setupPowerShell(); err != nil {
		t.Fatal(err)
	}

	// runHook passing with policy & quiet=false
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("policies:\n  type: raw\n  localPolicies:\n    - name: ok\n      rules:\n        max_files_changed: 50\nhooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	allFiles = true
	if err := runHook(runCmd, []string{"pre-commit"}); err != nil {
		t.Errorf("expected passing runHook with policy: %v", err)
	}
	allFiles = false

	// setupBash/Zsh/Fish when files already contain hookrunner
	if err := setupBash(); err != nil {
		t.Fatal(err)
	}
	if err := setupZsh(); err != nil {
		t.Fatal(err)
	}
	if err := setupFish(); err != nil {
		t.Fatal(err)
	}
	if err := setupPowerShell(); err != nil {
		t.Fatal(err)
	}

	// runHook with cleanRoom + assumeYes + policy failure (verifies defer cleanup still runs)
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("policies:\n  type: raw\n  localPolicies:\n    - name: fail\n      rules:\n        max_files_changed: 0\n        required_files: [NONEXISTENT_REQ]\nhooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanRoom = true
	assumeYes = true
	allFiles = true
	if err := runHook(runCmd, []string{"pre-commit"}); err == nil {
		t.Error("expected policy failure in clean-room")
	}
	cleanRoom = false
	assumeYes = false
	allFiles = false

	// sync, bench, watch, ci init (github + gitlab), ticket-msg, doctor --fix, --format sarif
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("tools:\n  go:\n    version: \"1.21\"\npolicies:\n  type: raw\n  localPolicies:\n    - name: ok\n      rules:\n        required_files: [NONEXISTENT_REQ]\nhooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ciProvider = "github"
	if err := runCIInit(ciInitCmd, nil); err != nil {
		t.Fatalf("runCIInit github failed: %v", err)
	}
	ciProvider = "gitlab"
	if err := runCIInit(ciInitCmd, nil); err != nil {
		t.Fatalf("runCIInit gitlab failed: %v", err)
	}
	ciProvider = "bad"
	if err := runCIInit(ciInitCmd, nil); err == nil {
		t.Error("expected error for invalid CI provider")
	}
	ciProvider = "github"

	if err := runBench(benchCmd, nil); err != nil {
		t.Fatalf("runBench failed: %v", err)
	}

	doctorFix = true
	if err := runDoctor(doctorCmd, nil); err != nil {
		t.Fatalf("runDoctor --fix failed: %v", err)
	}
	doctorFix = false

	watchInterval = 1 * time.Millisecond
	watchMaxRuns = 1
	if err := runWatch(watchCmd, nil); err != nil {
		t.Fatalf("runWatch failed: %v", err)
	}
	watchMaxRuns = 0

	// ticket-msg on branch feat/PROJ-42-test
	if out, brErr := exec.Command("git", "checkout", "-b", "feat/PROJ-42-test").CombinedOutput(); brErr != nil {
		t.Fatalf("git checkout failed: %v\n%s", brErr, string(out))
	}
	tMsg := filepath.Join(dir, "T_MSG")
	if err := os.WriteFile(tMsg, []byte("add login"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runTicketMsg(ticketMsgCmd, []string{tMsg}); err != nil {
		t.Fatalf("runTicketMsg failed: %v", err)
	}
	if got, readErr := os.ReadFile(tMsg); readErr != nil || !strings.HasPrefix(string(got), "[PROJ-42]") {
		t.Errorf("expected [PROJ-42] prefix, got %q (%v)", string(got), readErr)
	}

	// --format sarif on policy failure
	outputFormat = "sarif"
	allFiles = true
	if err := runHook(runCmd, []string{"pre-commit"}); err == nil {
		t.Error("expected SARIF policy failure")
	}
	outputFormat = "text"
	allFiles = false

	// sync with no tools
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// sync with failing tool & runBench empty & ticket-msg edge cases
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("tools:\n  badtool:\n    version: \"1.0\"\n    install:\n      linux: http://127.0.0.1:1/x.tar.gz\n      darwin: http://127.0.0.1:1/x.tar.gz\n      windows: http://127.0.0.1:1/x.tar.gz\nhooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runSync(syncCmd, nil); err == nil {
		t.Error("expected runSync error for unreachable tool URL")
	}

	// runTicketMsg when ticket already present & missing file
	if err := runTicketMsg(ticketMsgCmd, []string{tMsg}); err != nil {
		t.Errorf("runTicketMsg idempotent check failed: %v", err)
	}
	if err := runTicketMsg(ticketMsgCmd, []string{filepath.Join(dir, "missing-msg")}); err == nil {
		t.Error("expected error for missing ticket-msg file")
	}

	// runBench & runWatch & runCIInit in empty dir
	emptyBenchDir := t.TempDir()
	t.Chdir(emptyBenchDir)
	if err := runBench(benchCmd, nil); err != nil {
		t.Errorf("runBench empty dir failed: %v", err)
	}
	if err := runCIInit(ciInitCmd, nil); err == nil {
		t.Error("expected runCIInit error without hooks.yaml")
	}
	if err := runWatch(watchCmd, nil); err == nil {
		t.Error("expected runWatch error without hooks.yaml")
	}
	if err := runSync(syncCmd, nil); err == nil {
		t.Error("expected runSync error without hooks.yaml")
	}

	// install --prepare & watch detecting modified file
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: ok\n      run: echo ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	installPrep = true
	if err := runInstall(installCmd, nil); err != nil {
		t.Fatalf("runInstall --prepare failed: %v", err)
	}
	installPrep = false

	doctorFix = true
	if err := runDoctor(doctorCmd, nil); err != nil {
		t.Fatalf("runDoctor --fix failed: %v", err)
	}
	doctorFix = false

	// runWatch detecting a modified file
	watchInterval = 15 * time.Millisecond
	watchMaxRuns = 3
	go func() {
		time.Sleep(10 * time.Millisecond)
		_ = os.WriteFile(filepath.Join(dir, "watched.txt"), []byte("changed"), 0600) //nolint:errcheck // async watch trigger
	}()
	if err := runWatch(watchCmd, nil); err != nil {
		t.Fatalf("runWatch change trigger failed: %v", err)
	}
	watchMaxRuns = 0
}
