package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindRepoRoot(t *testing.T) {
	root, err := FindRepoRoot()
	if err != nil {
		t.Skipf("not in a git repository: %v", err)
	}

	if root == "" {
		t.Error("repo root should not be empty")
	}

	if !filepath.IsAbs(root) {
		t.Error("repo root should be absolute path")
	}
}

func TestGetStagedFiles(t *testing.T) {
	if !IsInsideWorkTree() {
		t.Skip("not in a git repository")
	}

	files, err := GetStagedFiles()
	if err != nil {
		t.Fatalf("failed to get staged files: %v", err)
	}

	if files == nil {
		files = []string{}
	}

	for _, f := range files {
		if f == "" {
			t.Error("file should not be empty string")
		}
	}
}

func TestGetAllFiles(t *testing.T) {
	if !IsInsideWorkTree() {
		t.Skip("not in a git repository")
	}

	files, err := GetAllFiles()
	if err != nil {
		t.Fatalf("failed to get files: %v", err)
	}

	if len(files) == 0 {
		t.Error("expected at least one file in repo")
	}

	for _, f := range files {
		if f == "" {
			t.Error("file should not be empty string")
		}
	}
}

func TestIsInsideWorkTree(t *testing.T) {
	result := IsInsideWorkTree()
	t.Logf("IsInsideWorkTree: %v", result)
}

func TestInstallHook(t *testing.T) {
	if !IsInsideWorkTree() {
		t.Skip("not in a git repository")
	}

	err := InstallHook("pre-commit", "/path/to/binary")
	if err != nil {
		t.Fatalf("failed to install hook: %v", err)
	}

	root, rootErr := FindRepoRoot()
	if rootErr != nil {
		t.Fatalf("FindRepoRoot failed: %v", rootErr)
	}
	hookPath := filepath.Join(root, ".git", "hooks", "pre-commit")

	if _, statErr := os.Stat(hookPath); os.IsNotExist(statErr) {
		t.Error("hook file should exist")
	}

	content, err := os.ReadFile(hookPath)
	if err != nil {
		t.Fatalf("failed to read hook: %v", err)
	}

	if len(content) == 0 {
		t.Error("hook content should not be empty")
	}
}

func TestUninstallHook(t *testing.T) {
	if !IsInsideWorkTree() {
		t.Skip("not in a git repository")
	}

	err := InstallHook("test-hook", "/path/to/binary")
	if err != nil {
		t.Fatalf("failed to install hook: %v", err)
	}

	err = UninstallHook("test-hook")
	if err != nil {
		t.Fatalf("failed to uninstall hook: %v", err)
	}

	root, rootErr := FindRepoRoot()
	if rootErr != nil {
		t.Fatalf("FindRepoRoot failed: %v", rootErr)
	}
	hookPath := filepath.Join(root, ".git", "hooks", "test-hook")

	if _, statErr := os.Stat(hookPath); !os.IsNotExist(statErr) {
		t.Error("hook file should not exist after uninstall")
	}
}

func TestUninstallHook_NotExists(t *testing.T) {
	if !IsInsideWorkTree() {
		t.Skip("not in a git repository")
	}

	err := UninstallHook("nonexistent-hook")
	if err != nil {
		t.Errorf("uninstalling nonexistent hook should not error: %v", err)
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "add", "a.txt").CombinedOutput(); err != nil {
		t.Fatalf("git add failed: %v\n%s", err, string(out))
	}
	if out, err := exec.Command("git", "commit", "-m", "init").CombinedOutput(); err != nil {
		t.Fatalf("git commit failed: %v\n%s", err, string(out))
	}
	return dir
}

func TestTempRepo_HooksStashCleanRoomAndPushFiles(t *testing.T) {
	dir := initTempGitRepo(t)

	hooksDir, err := FindHooksDir()
	if err != nil || !strings.HasSuffix(hooksDir, "hooks") {
		t.Fatalf("FindHooksDir failed: %v, %s", err, hooksDir)
	}
	gitDir, err := FindGitDir()
	if err != nil || gitDir == "" {
		t.Fatalf("FindGitDir failed: %v", err)
	}
	if IsMerging() || IsRebasing() {
		t.Error("fresh repo should not be merging or rebasing")
	}

	// Install backup + uninstall restore
	hookPath := filepath.Join(hooksDir, "pre-commit")
	_ = os.MkdirAll(hooksDir, 0755)
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\necho custom\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := UninstallHook("pre-commit"); err == nil {
		t.Error("UninstallHook should refuse to remove non-HookRunner hook")
	}
	if err := InstallHook("pre-commit", "/usr/local/bin/hookrunner"); err != nil {
		t.Fatalf("InstallHook failed: %v", err)
	}
	data, _ := os.ReadFile(hookPath)
	if !strings.Contains(string(data), `"$@"`) {
		t.Error("installed hook should forward \"$@\"")
	}
	if err := UninstallHook("pre-commit"); err != nil {
		t.Fatalf("UninstallHook failed: %v", err)
	}
	restored, _ := os.ReadFile(hookPath)
	if !strings.Contains(string(restored), "echo custom") {
		t.Errorf("expected custom hook restored, got %s", string(restored))
	}

	// GetPushFiles fallback
	pushFiles, err := GetPushFiles()
	if err != nil || len(pushFiles) == 0 {
		t.Fatalf("GetPushFiles failed: %v, %v", err, pushFiles)
	}

	// StashUnstaged & PopStash + StageFiles + CleanRoom
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := StageFiles(dir, []string{"a.txt"}); err != nil {
		t.Fatalf("StageFiles failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked.txt"), []byte("unstaged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if !HasUnstagedChanges() {
		t.Error("expected HasUnstagedChanges true")
	}
	stashed, err := StashUnstaged()
	if err != nil || !stashed {
		t.Fatalf("StashUnstaged failed: stashed=%v err=%v", stashed, err)
	}
	if err := PopStash(); err != nil {
		t.Fatalf("PopStash failed: %v", err)
	}

	cr, err := CreateCleanRoom()
	if err != nil {
		t.Fatalf("CreateCleanRoom failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cr, "a.txt")); err != nil {
		t.Errorf("expected a.txt in clean room: %v", err)
	}
	if err := CleanupCleanRoom(cr); err != nil {
		t.Fatalf("CleanupCleanRoom failed: %v", err)
	}
	if err := CleanupCleanRoom(""); err != nil {
		t.Fatalf("CleanupCleanRoom empty failed: %v", err)
	}

	// Merge & rebase markers
	_ = os.WriteFile(filepath.Join(gitDir, "MERGE_HEAD"), []byte("0000"), 0600)
	if !IsMerging() {
		t.Error("expected IsMerging true")
	}
	_ = os.Remove(filepath.Join(gitDir, "MERGE_HEAD"))
	_ = os.WriteFile(filepath.Join(gitDir, "REBASE_HEAD"), []byte("0000"), 0600)
	if !IsRebasing() {
		t.Error("expected IsRebasing true")
	}
	_ = os.Remove(filepath.Join(gitDir, "REBASE_HEAD"))

	if err := InstallHook("bad hook", "/bin/true"); err == nil {
		t.Error("expected invalid hook type error")
	}
	if err := StageFiles(dir, nil); err != nil {
		t.Errorf("StageFiles nil should be no-op: %v", err)
	}

	// Non-git dir checks
	nonGit := t.TempDir()
	_ = os.Chdir(nonGit)
	if IsInsideWorkTree() || IsMerging() || IsRebasing() || HasUnstagedChanges() {
		t.Error("expected false in non-git dir")
	}
	if _, err := FindRepoRoot(); err == nil {
		t.Error("expected FindRepoRoot error in non-git dir")
	}
	if _, err := FindHooksDir(); err == nil {
		t.Error("expected FindHooksDir error in non-git dir")
	}
	if _, err := FindGitDir(); err == nil {
		t.Error("expected FindGitDir error in non-git dir")
	}

	// Test GetPushFiles with a bare upstream remote
	remoteDir := t.TempDir()
	_ = exec.Command("git", "init", "--bare", remoteDir).Run()
	localDir := initTempGitRepo(t)
	_ = exec.Command("git", "remote", "add", "origin", remoteDir).Run()
	_ = exec.Command("git", "push", "-u", "origin", "HEAD").Run()
	_ = os.WriteFile(filepath.Join(localDir, "pushed.txt"), []byte("p\n"), 0600)
	_ = exec.Command("git", "add", "pushed.txt").Run()
	_ = exec.Command("git", "commit", "-m", "second").Run()
	pf, err := GetPushFiles()
	if err != nil || len(pf) != 1 || pf[0] != "pushed.txt" {
		t.Errorf("expected [pushed.txt], got pf=%v err=%v", pf, err)
	}
}
