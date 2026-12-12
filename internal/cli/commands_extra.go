package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ashavijit/hookrunner/internal/config"
	"github.com/ashavijit/hookrunner/internal/executor"
	"github.com/ashavijit/hookrunner/internal/git"
	"github.com/ashavijit/hookrunner/internal/metrics"
	"github.com/ashavijit/hookrunner/internal/tool"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

var (
	ciProvider    string
	watchInterval time.Duration
	watchMaxRuns  int
	doctorFix     bool
	installPrep   bool
	outputFormat  string
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Pre-fetch and verify all configured tools in parallel",
	RunE:  runSync,
}

var benchCmd = &cobra.Command{
	Use:   "bench",
	Short: "Show hook runtime benchmarks and slow-hook alerts",
	RunE:  runBench,
}

var watchCmd = &cobra.Command{
	Use:   "watch",
	Short: "Watch repository files and run pre-commit hooks incrementally",
	RunE:  runWatch,
}

var ciCmd = &cobra.Command{
	Use:   "ci",
	Short: "Generate CI workflows from hooks.yaml",
}

var ciInitCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate CI workflow file (.github/workflows/hooks.yml or .gitlab-ci.yml)",
	RunE:  runCIInit,
}

var ticketMsgCmd = &cobra.Command{
	Use:   "ticket-msg [commit-msg-file]",
	Short: "Prepend branch ticket ID (e.g. PROJ-123) to commit message",
	Args:  cobra.ExactArgs(1),
	RunE:  runTicketMsg,
}

func init() {
	runCmd.Flags().StringVar(&outputFormat, "format", "text", "Output format (text, json, sarif)")
	installCmd.Flags().BoolVar(&installPrep, "prepare", false, "Pre-fetch all configured tools after installing hooks")
	doctorCmd.Flags().BoolVar(&doctorFix, "fix", false, "Automatically repair hook permissions and .gitignore")
	ciInitCmd.Flags().StringVar(&ciProvider, "provider", "github", "CI provider (github, gitlab)")
	watchCmd.Flags().DurationVar(&watchInterval, "interval", 2*time.Second, "Polling interval for file changes")
	watchCmd.Flags().IntVar(&watchMaxRuns, "max-runs", 0, "Stop after N watch cycles (0 = unlimited)")

	ciCmd.AddCommand(ciInitCmd)
	rootCmd.AddCommand(syncCmd, benchCmd, watchCmd, ciCmd, ticketMsgCmd)
}

func runSync(cmd *cobra.Command, args []string) error {
	workDir, err := resolveWorkDir()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(workDir)
	if err != nil {
		return err
	}
	if len(cfg.Tools) == 0 {
		fmt.Println("No tools defined in config")
		return nil
	}

	cacheDir := filepath.Join(workDir, ".hooks", "cache")
	toolMgr := tool.NewManager(cacheDir)

	names := make([]string, 0, len(cfg.Tools))
	for name := range cfg.Tools {
		names = append(names, name)
	}
	sort.Strings(names)

	var wg sync.WaitGroup
	errs := make([]error, len(names))
	for i, name := range names {
		wg.Add(1)
		go func(idx int, toolName string) {
			defer wg.Done()
			tCfg := cfg.GetTool(toolName)
			_, ensureErr := toolMgr.EnsureTool(toolName, tCfg)
			errs[idx] = ensureErr
		}(i, name)
	}
	wg.Wait()

	var failed int
	for i, name := range names {
		if errs[i] != nil {
			fmt.Printf("[FAIL] %s: %v\n", name, errs[i])
			failed++
		} else {
			fmt.Printf("[OK] %s synced\n", name)
		}
	}
	if failed > 0 {
		return &ExitError{Code: 1, Message: fmt.Sprintf("%d tool(s) failed to sync", failed)}
	}
	return nil
}

func runBench(cmd *cobra.Command, args []string) error {
	workDir, err := resolveWorkDir()
	if err != nil {
		return err
	}
	store, err := metrics.Load(workDir)
	if err != nil {
		return err
	}
	summaries := metrics.Summarize(store)
	if len(summaries) == 0 {
		fmt.Println("No hook metrics recorded yet. Run 'hookrunner run pre-commit' first.")
		return nil
	}

	fmt.Printf("%-20s %6s %10s %10s %10s\n", "HOOK", "RUNS", "AVG(ms)", "MAX(ms)", "LAST(ms)")
	for _, s := range summaries {
		fmt.Printf("%-20s %6d %10d %10d %10d\n", s.Name, s.Runs, s.AvgMs, s.MaxMs, s.LastMs)
	}
	return nil
}

func runWatch(cmd *cobra.Command, args []string) error {
	workDir, err := resolveWorkDir()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(workDir)
	if err != nil {
		return err
	}

	cacheDir := filepath.Join(workDir, ".hooks", "cache")
	toolMgr := tool.NewManager(cacheDir)
	execInst := executor.New(cfg, toolMgr, workDir)

	prev := snapshotModTimes(workDir)
	runs := 0
	for {
		if watchMaxRuns > 0 && runs >= watchMaxRuns {
			return nil
		}
		time.Sleep(watchInterval)
		runs++

		curr := snapshotModTimes(workDir)
		var changed []string
		for path, mod := range curr {
			if oldMod, ok := prev[path]; !ok || mod.After(oldMod) {
				changed = append(changed, path)
			}
		}
		prev = curr
		if len(changed) == 0 {
			continue
		}
		sort.Strings(changed)
		results := execInst.Run("pre-commit", changed, false)
		executor.PrintResults(results, verbose, quiet)
	}
}

func snapshotModTimes(root string) map[string]time.Time {
	m := make(map[string]time.Time)
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error { //nolint:errcheck // best-effort snapshot
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() && (name == ".git" || name == ".hookrunner" || name == ".hooks" || name == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil {
			if rel, relErr := filepath.Rel(root, p); relErr == nil {
				m[filepath.ToSlash(rel)] = info.ModTime()
			}
		}
		return nil
	})
	return m
}

func runCIInit(cmd *cobra.Command, args []string) error {
	workDir, err := resolveWorkDir()
	if err != nil {
		return err
	}
	cfg, _, err := config.Load(workDir)
	if err != nil {
		return err
	}

	hookTypes := make([]string, 0, len(cfg.Hooks))
	for ht := range cfg.Hooks {
		hookTypes = append(hookTypes, ht)
	}
	sort.Strings(hookTypes)

	switch strings.ToLower(ciProvider) {
	case "github":
		outPath := filepath.Join(workDir, ".github", "workflows", "hooks.yml")
		if mkErr := os.MkdirAll(filepath.Dir(outPath), 0755); mkErr != nil {
			return mkErr
		}
		var sb strings.Builder
		sb.WriteString("name: HookRunner CI\n\non:\n  push:\n    branches: [main, master]\n  pull_request:\n\njobs:\n  hooks:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n      - uses: actions/setup-go@v5\n        with:\n          go-version: '1.24'\n      - name: Install HookRunner\n        run: go install github.com/ashavijit/hookrunner/cmd/hookrunner@latest\n      - name: Sync tools\n        run: hookrunner sync\n")
		for _, ht := range hookTypes {
			sb.WriteString(fmt.Sprintf("      - name: Run %s\n        run: hookrunner run %s --all-files\n", ht, ht))
		}
		if writeErr := os.WriteFile(outPath, []byte(sb.String()), 0600); writeErr != nil {
			return writeErr
		}
		fmt.Printf("Created %s\n", outPath)
	case "gitlab":
		outPath := filepath.Join(workDir, ".gitlab-ci.yml")
		var sb strings.Builder
		sb.WriteString("stages:\n  - hooks\n\nhookrunner:\n  stage: hooks\n  image: golang:1.24\n  script:\n    - go install github.com/ashavijit/hookrunner/cmd/hookrunner@latest\n    - hookrunner sync\n")
		for _, ht := range hookTypes {
			sb.WriteString(fmt.Sprintf("    - hookrunner run %s --all-files\n", ht))
		}
		if writeErr := os.WriteFile(outPath, []byte(sb.String()), 0600); writeErr != nil {
			return writeErr
		}
		fmt.Printf("Created %s\n", outPath)
	default:
		return fmt.Errorf("unsupported CI provider %q (use github or gitlab)", ciProvider)
	}
	return nil
}

var branchTicketRe = regexp.MustCompile(`([A-Z][A-Z0-9]+-\d+)`)

func runTicketMsg(cmd *cobra.Command, args []string) error {
	msgPath := args[0]
	data, err := os.ReadFile(msgPath)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", msgPath, err)
	}
	out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return nil
	}
	branch := strings.TrimSpace(string(out))
	match := branchTicketRe.FindString(branch)
	if match == "" {
		return nil
	}
	content := string(data)
	if strings.Contains(content, match) {
		return nil
	}
	updated := fmt.Sprintf("[%s] %s", match, strings.TrimLeft(content, " \t"))
	return os.WriteFile(msgPath, []byte(updated), 0600)
}

func repairDoctorIssues(workDir string) {
	green := color.New(color.FgGreen).SprintFunc()
	if hooksDir, err := git.FindHooksDir(); err == nil {
		if entries, readErr := os.ReadDir(hooksDir); readErr == nil {
			for _, e := range entries {
				if e.IsDir() || strings.HasSuffix(e.Name(), ".sample") {
					continue
				}
				p := filepath.Join(hooksDir, e.Name())
				//nolint:gosec // G302: git hook scripts must be executable
				if chErr := os.Chmod(p, 0755); chErr == nil {
					fmt.Printf("%s Repaired permissions on %s\n", green("[FIX]"), e.Name())
				}
			}
		}
	}

	gitignorePath := filepath.Join(workDir, ".gitignore")
	data, err := os.ReadFile(gitignorePath)
	if err != nil || !strings.Contains(string(data), ".hookrunner") {
		f, openErr := os.OpenFile(gitignorePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if openErr == nil {
			if len(data) > 0 && data[len(data)-1] != '\n' {
				_, _ = f.WriteString("\n") //nolint:errcheck // best-effort newline
			}
			_, _ = f.WriteString(".hookrunner/\n") //nolint:errcheck // best-effort gitignore entry
			_ = f.Close()
			fmt.Printf("%s Added '.hookrunner/' to .gitignore\n", green("[FIX]"))
		}
	}
}
