package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// AllHookTypes lists all standard Git hook names.
var AllHookTypes = []string{
	"applypatch-msg",
	"pre-applypatch",
	"post-applypatch",
	"pre-commit",
	"pre-merge-commit",
	"prepare-commit-msg",
	"commit-msg",
	"post-commit",
	"pre-rebase",
	"post-checkout",
	"post-merge",
	"pre-push",
	"post-rewrite",
}

func FindGitDir() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--git-dir")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(dir) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(cwd, dir)
	}
	return filepath.Clean(dir), nil
}

func FindHooksDir() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--git-path", "hooks")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(dir) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(cwd, dir)
	}
	return filepath.Clean(dir), nil
}

func IsMerging() bool {
	gitDir, err := FindGitDir()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(gitDir, "MERGE_HEAD"))
	return err == nil
}

func IsRebasing() bool {
	gitDir, err := FindGitDir()
	if err != nil {
		return false
	}
	for _, marker := range []string{"REBASE_HEAD", "rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(filepath.Join(gitDir, marker)); err == nil {
			return true
		}
	}
	return false
}

func FindRepoRoot() (string, error) {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("not a git repository: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func GetStagedFiles() ([]string, error) {
	cmd := exec.Command("git", "diff", "--cached", "--name-only", "--diff-filter=ACMR")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get staged files: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var files []string
	for _, line := range lines {
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

func GetAllFiles() ([]string, error) {
	cmd := exec.Command("git", "ls-files")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get files: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var files []string
	for _, line := range lines {
		if line != "" {
			files = append(files, line)
		}
	}
	return files, nil
}

const hookMarker = "# HookRunner - Auto-generated hook script"

func shellEscapeDoubleQuoted(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`")
	return r.Replace(s)
}

func GetPushFiles() ([]string, error) {
	cmd := exec.Command("git", "diff", "--name-only", "--diff-filter=ACMR", "@{push}..HEAD")
	out, err := cmd.Output()
	if err != nil {
		// Fallback when no upstream tracking branch is configured yet.
		cmd = exec.Command("git", "diff-tree", "--root", "--no-commit-id", "--name-only", "--diff-filter=ACMR", "-r", "HEAD")
		out, err = cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("failed to get push files: %w", err)
		}
	}
	return parseLines(string(out)), nil
}

func parseLines(raw string) []string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	var files []string
	for _, line := range lines {
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

func HasUnstagedChanges() bool {
	cmd := exec.Command("git", "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) >= 2 && (line[1] != ' ' || strings.HasPrefix(line, "??")) {
			return true
		}
	}
	return false
}

// StashUnstaged stashes unstaged/untracked changes while keeping staged changes in the index.
// Returns true if a stash was created.
func StashUnstaged() (bool, error) {
	if !HasUnstagedChanges() {
		return false, nil
	}
	beforeOut, _ := exec.Command("git", "rev-parse", "--verify", "-q", "refs/stash").Output() //nolint:errcheck // optional stash check
	cmd := exec.Command("git", "stash", "push", "--keep-index", "--include-untracked", "-m", "hookrunner-autostash")
	if out, err := cmd.CombinedOutput(); err != nil {
		return false, fmt.Errorf("failed to stash unstaged changes: %w\n%s", err, string(out))
	}
	afterOut, _ := exec.Command("git", "rev-parse", "--verify", "-q", "refs/stash").Output() //nolint:errcheck // optional stash check
	return strings.TrimSpace(string(beforeOut)) != strings.TrimSpace(string(afterOut)) || len(afterOut) > 0 && len(beforeOut) == 0, nil
}

func PopStash() error {
	cmd := exec.Command("git", "stash", "pop", "--quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to restore stashed changes: %w\n%s", err, string(out))
	}
	return nil
}

func InstallHook(hookType string, binaryPath string) error {
	if strings.ContainsAny(hookType, " \t\n\r/\\\"'$`") || hookType == "" {
		return fmt.Errorf("invalid hook type: %q", hookType)
	}

	hooksDir, err := FindHooksDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(hooksDir, 0755); err != nil {
		return fmt.Errorf("failed to create hooks directory: %w", err)
	}

	hookPath := filepath.Join(hooksDir, hookType)
	if existing, err := os.ReadFile(hookPath); err == nil {
		if !strings.Contains(string(existing), hookMarker) {
			backupPath := hookPath + ".hookrunner-backup"
			//nolint:gosec // G306: preserve executable hook permissions
			if err := os.WriteFile(backupPath, existing, 0755); err != nil {
				return fmt.Errorf("failed to backup existing hook: %w", err)
			}
		}
	}

	binaryPath = strings.ReplaceAll(binaryPath, "\\", "/")
	escapedBin := shellEscapeDoubleQuoted(binaryPath)

	// Generate a smart hook script that finds hookrunner dynamically
	// and forwards git hook arguments ("$@") such as the commit-msg file path.
	content := fmt.Sprintf(`#!/bin/sh
%s
# This script finds hookrunner dynamically to avoid path issues

# Try the installed path first
if [ -x "%s" ]; then
    exec "%s" run %s "$@"
fi

# Try finding hookrunner in PATH
if command -v hookrunner >/dev/null 2>&1; then
    exec hookrunner run %s "$@"
fi

# Try common installation locations
for dir in "$GOPATH/bin" "$HOME/go/bin" "$HOME/.local/bin" "/usr/local/bin" "."; do
    if [ -x "$dir/hookrunner" ]; then
        exec "$dir/hookrunner" run %s "$@"
    fi
    # Windows executable
    if [ -x "$dir/hookrunner.exe" ]; then
        exec "$dir/hookrunner.exe" run %s "$@"
    fi
done

# Try the current directory (for development)
if [ -x "./hookrunner" ]; then
    exec ./hookrunner run %s "$@"
fi
if [ -x "./hookrunner.exe" ]; then
    exec ./hookrunner.exe run %s "$@"
fi

echo "ERROR: hookrunner not found!"
echo ""
echo "Please install hookrunner using one of these methods:"
echo "  go install github.com/ashavijit/hookrunner/cmd/hookrunner@latest"
echo "  curl -sSL https://raw.githubusercontent.com/ashavijit/hookrunner/master/scripts/install.sh | bash"
echo ""
echo "Or reinstall hooks after building:"
echo "  hookrunner install"
exit 1
`, hookMarker, escapedBin, escapedBin, hookType, hookType, hookType, hookType, hookType, hookType)

	//nolint:gosec // G306: Hook script must be executable (0755)
	if err := os.WriteFile(hookPath, []byte(content), 0755); err != nil {
		return fmt.Errorf("failed to write hook: %w", err)
	}

	return nil
}

func UninstallHook(hookType string) error {
	hooksDir, err := FindHooksDir()
	if err != nil {
		return err
	}

	hookPath := filepath.Join(hooksDir, hookType)
	data, err := os.ReadFile(hookPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read hook: %w", err)
	}

	if !strings.Contains(string(data), hookMarker) {
		return fmt.Errorf("refusing to remove non-HookRunner hook at %s", hookPath)
	}

	if err := os.Remove(hookPath); err != nil {
		return fmt.Errorf("failed to remove hook: %w", err)
	}

	backupPath := hookPath + ".hookrunner-backup"
	if _, err := os.Stat(backupPath); err == nil {
		if err := os.Rename(backupPath, hookPath); err != nil {
			return fmt.Errorf("failed to restore backup hook: %w", err)
		}
	}

	return nil
}

func StageFiles(repoRoot string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, files...)
	//nolint:gosec // G204: git add with explicit "--" separator
	cmd := exec.Command("git", args...)
	cmd.Dir = repoRoot
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to stage fixed files: %w\n%s", err, string(output))
	}
	return nil
}

func IsInsideWorkTree() bool {
	cmd := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

func CreateCleanRoom() (string, error) {
	repoRoot, err := FindRepoRoot()
	if err != nil {
		return "", err
	}

	tempDir, err := os.MkdirTemp("", "hookrunner-cleanroom-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp directory: %w", err)
	}

	// --prefix must end with a trailing slash
	//nolint:gosec // G204: tempDir is safely generated by os.MkdirTemp, not user input
	cmd := exec.Command("git", "checkout-index", "--all", "--prefix="+tempDir+"/")
	cmd.Dir = repoRoot
	if output, err := cmd.CombinedOutput(); err != nil {
		os.RemoveAll(tempDir)
		return "", fmt.Errorf("failed to extract staged files: %w\n%s", err, string(output))
	}

	return tempDir, nil
}

func CleanupCleanRoom(path string) error {
	if path == "" {
		return nil
	}
	return os.RemoveAll(path)
}
