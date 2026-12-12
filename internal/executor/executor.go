package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/ashavijit/hookrunner/internal/cache"
	"github.com/ashavijit/hookrunner/internal/config"
	"github.com/ashavijit/hookrunner/internal/dag"
	"github.com/ashavijit/hookrunner/internal/git"
	luapkg "github.com/ashavijit/hookrunner/internal/lua"
	"github.com/ashavijit/hookrunner/internal/policy"
	"github.com/ashavijit/hookrunner/internal/tool"
	"github.com/ashavijit/hookrunner/internal/workspace"
	"github.com/fatih/color"
)

type Result struct {
	Name       string
	Success    bool
	Skipped    bool
	Duration   time.Duration
	Output     string
	Error      error
	stageFiles []string
}

type Options struct {
	Verbose      bool
	Quiet        bool
	Fix          bool
	FailFast     bool
	DryRun       bool
	JSONOutput   bool
	NoColor      bool
	UseCache     bool
	Force        bool
	SkipHooks    []string
	OnlyHooks    []string
	HookArgs     []string
	Stdin        io.Reader
	ConfirmStage func(files []string) bool
	CommitMsg    string
}

type Executor struct {
	toolMgr        *tool.Manager
	config         *config.Config
	workDir        string
	opts           Options
	cache          *cache.Cache
	effectiveRules *policy.PolicyRules
	stdinBytes     []byte
}

func New(cfg *config.Config, toolMgr *tool.Manager, workDir string) *Executor {
	return &Executor{
		toolMgr: toolMgr,
		config:  cfg,
		workDir: workDir,
		opts:    Options{FailFast: true},
		cache:   cache.New(workDir),
	}
}

func (e *Executor) SetOptions(opts Options) {
	e.opts = opts
}

func (e *Executor) Run(hookType string, files []string, allFiles bool) []Result {
	hooks := e.config.GetHooks(hookType)
	if len(hooks) == 0 {
		return nil
	}

	graph := dag.BuildGraph(hooks)
	if graph.HasCycle() {
		return []Result{{
			Name:    "dag",
			Success: false,
			Error:   fmt.Errorf("circular dependency detected in hook graph"),
		}}
	}

	executionPlan := graph.GetExecutionPlan()

	// Dry-run mode: show what would run without executing
	if e.opts.DryRun {
		return e.dryRun(executionPlan, files, allFiles)
	}

	if e.opts.Stdin != nil {
		if data, err := io.ReadAll(e.opts.Stdin); err == nil {
			e.stdinBytes = data
		}
	} else {
		e.stdinBytes = nil
	}

	var results []Result
	failed := false
	totalHooks := 0
	for _, batch := range executionPlan {
		totalHooks += len(batch)
	}

	hookIndex := 0
	for _, batch := range executionPlan {
		if failed && e.opts.FailFast {
			break
		}

		// Show progress for parallel batch
		if !e.opts.Quiet && len(batch) > 1 && e.opts.Verbose {
			names := make([]string, len(batch))
			for i, h := range batch {
				names[i] = h.Name
			}
			fmt.Printf("Running in parallel: %s\n", strings.Join(names, ", "))
		}

		batchResults := e.runBatch(batch, files, allFiles)
		results = append(results, batchResults...)

		var filesToStage []string
		for i, r := range batchResults {
			hookIndex++
			if len(r.stageFiles) > 0 {
				filesToStage = append(filesToStage, r.stageFiles...)
			}
			if !r.Success && !r.Skipped {
				failed = true
				if e.opts.FailFast || (i < len(batch) && batch[i].FailFast) {
					break
				}
			}
		}
		if len(filesToStage) > 0 {
			shouldStage := true
			if e.opts.ConfirmStage != nil {
				shouldStage = e.opts.ConfirmStage(filesToStage)
			}
			if shouldStage {
				if stageErr := git.StageFiles(e.workDir, filesToStage); stageErr != nil {
					results = append(results, Result{
						Name:    "stage_fixed",
						Success: false,
						Error:   stageErr,
					})
					failed = true
				}
			}
		}
	}

	return results
}

func (e *Executor) dryRun(executionPlan [][]config.Hook, files []string, allFiles bool) []Result {
	var results []Result
	cyan := color.New(color.FgCyan).SprintFunc()

	fmt.Println(cyan("Dry-run mode: showing hooks that would execute"))
	fmt.Println()

	level := 1
	for _, batch := range executionPlan {
		if len(batch) > 1 {
			fmt.Printf("Level %d (parallel):\n", level)
		} else {
			fmt.Printf("Level %d:\n", level)
		}

		for _, hook := range batch {
			skip, reason := e.shouldSkip(hook)
			if skip {
				fmt.Printf("  ⊘ %s (would skip: %s)\n", hook.Name, reason)
				results = append(results, Result{Name: hook.Name, Skipped: true, Success: true})
				continue
			}

			matchedFiles := files
			if !allFiles {
				matchedFiles = e.filterFiles(files, hook)
			}

			if len(matchedFiles) == 0 && !allFiles {
				fmt.Printf("  ⊘ %s (no matching files)\n", hook.Name)
				results = append(results, Result{Name: hook.Name, Skipped: true, Success: true})
				continue
			}

			args := hook.Args
			if e.opts.Fix && len(hook.FixArgs) > 0 {
				args = hook.FixArgs
			}

			fmt.Printf("  ▶ %s\n", hook.Name)
			fmt.Printf("      tool: %s\n", hook.Tool)
			fmt.Printf("      args: %v\n", args)
			if !allFiles && len(matchedFiles) <= 5 {
				fmt.Printf("      files: %v\n", matchedFiles)
			} else if !allFiles {
				fmt.Printf("      files: %d matching\n", len(matchedFiles))
			}

			results = append(results, Result{Name: hook.Name, Success: true})
		}
		level++
		fmt.Println()
	}

	return results
}

func (e *Executor) CheckPolicies(files []string, commitMsg string) *policy.EvalResult {
	if e.config.Policies == nil {
		return nil
	}

	cacheDir := filepath.Join(e.workDir, ".hooks", "cache")
	registry := policy.NewRegistry(e.workDir, cacheDir)

	p := e.config.Policies
	userCfg := policy.FromConfigPolicies(p)

	merged, err := registry.Load(userCfg)
	if err != nil {
		return &policy.EvalResult{
			Passed:     false,
			Violations: []policy.Violation{{Rule: "load", Message: err.Error()}},
		}
	}

	if merged == nil {
		return nil
	}

	e.effectiveRules = &merged.EffectiveRules
	result := policy.EvaluateInDir(&merged.EffectiveRules, e.workDir, files, commitMsg)

	if len(merged.EffectiveRules.EnforceHooks) > 0 {
		configured := make(map[string]bool)
		for _, hookList := range e.config.Hooks {
			for _, h := range hookList {
				configured[h.Name] = true
			}
		}
		for _, requiredHook := range merged.EffectiveRules.EnforceHooks {
			if !configured[requiredHook] {
				result.Violations = append(result.Violations, policy.Violation{
					Rule:    "enforce_hooks",
					Message: fmt.Sprintf("required hook %q is not configured", requiredHook),
				})
			}
		}
		result.Passed = len(result.Violations) == 0
	}

	if len(p.LuaScripts) > 0 {
		type luaResult struct {
			script     string
			violations []policy.Violation
			err        error
		}

		results := make(chan luaResult, len(p.LuaScripts))
		var wg sync.WaitGroup

		for _, script := range p.LuaScripts {
			wg.Add(1)
			go func(s string) {
				defer wg.Done()
				luaRunner := luapkg.NewRunner(e.workDir)
				scriptPath := filepath.Join(e.workDir, s)
				luaResults, err := luaRunner.RunPolicy(scriptPath, files)

				lr := luaResult{script: s}
				if err != nil {
					lr.err = err
				} else {
					for _, r := range luaResults {
						if !r.Passed {
							lr.violations = append(lr.violations, policy.Violation{
								Rule:    "lua_policy",
								Message: r.Message,
							})
						}
					}
				}
				results <- lr
			}(script)
		}

		go func() {
			wg.Wait()
			close(results)
		}()

		for lr := range results {
			if lr.err != nil {
				result.Violations = append(result.Violations, policy.Violation{
					Rule:    "lua_script",
					Message: fmt.Sprintf("Lua error in %s: %v", lr.script, lr.err),
				})
			} else {
				result.Violations = append(result.Violations, lr.violations...)
			}
		}
		result.Passed = len(result.Violations) == 0
	}

	return &result
}

func (e *Executor) runBatch(hooks []config.Hook, files []string, allFiles bool) []Result {
	var wg sync.WaitGroup
	results := make([]Result, len(hooks))

	maxParallel := 0
	if e.effectiveRules != nil && e.effectiveRules.MaxParallelHooks > 0 {
		maxParallel = e.effectiveRules.MaxParallelHooks
	}
	var sem chan struct{}
	if maxParallel > 0 {
		sem = make(chan struct{}, maxParallel)
	}

	hasPiped := false
	for _, h := range hooks {
		if h.Piped {
			hasPiped = true
			break
		}
	}

	if hasPiped {
		for i, hook := range hooks {
			results[i] = e.runHook(hook, files, allFiles)
			if !results[i].Success && !results[i].Skipped && (e.opts.FailFast || hook.FailFast) {
				break
			}
		}
		return results
	}

	for i, hook := range hooks {
		wg.Add(1)
		go func(idx int, h config.Hook) {
			defer wg.Done()
			if sem != nil {
				sem <- struct{}{}
				defer func() { <-sem }()
			}
			results[idx] = e.runHook(h, files, allFiles)
		}(i, hook)
	}

	wg.Wait()
	return results
}

func evalCondition(cond string) bool {
	for _, part := range strings.Split(cond, ",") {
		c := strings.TrimSpace(part)
		if c == "" {
			continue
		}
		switch strings.ToLower(c) {
		case "merge":
			if git.IsMerging() {
				return true
			}
		case "rebase":
			if git.IsRebasing() {
				return true
			}
		case "ci":
			if os.Getenv("CI") != "" {
				return true
			}
		default:
			if val := os.Getenv(c); val != "" && val != "0" && val != "false" {
				return true
			}
		}
	}
	return false
}

func (e *Executor) shouldSkip(hook config.Hook) (bool, string) {
	if e.opts.Force {
		return false, ""
	}

	if len(e.opts.OnlyHooks) > 0 {
		matched := false
		for _, only := range e.opts.OnlyHooks {
			if only == hook.Name {
				matched = true
				break
			}
		}
		if !matched {
			return true, "--only filter"
		}
	}

	for _, skip := range e.opts.SkipHooks {
		if skip == hook.Name {
			return true, "SKIP"
		}
	}

	if hook.Skip != "" && evalCondition(hook.Skip) {
		return true, "skip condition"
	}

	if hook.Only != "" && !evalCondition(hook.Only) {
		return true, "only condition"
	}

	for _, excludeTag := range e.config.ExcludeTags {
		for _, hookTag := range hook.Tags {
			if excludeTag == hookTag {
				return true, fmt.Sprintf("excluded tag: %s", excludeTag)
			}
		}
	}

	return false, ""
}

func (e *Executor) runHook(hook config.Hook, files []string, allFiles bool) Result {
	start := time.Now()
	result := Result{Name: hook.Name}

	if skip, reason := e.shouldSkip(hook); skip {
		result.Skipped = true
		result.Success = true
		result.Duration = time.Since(start)
		result.Output = fmt.Sprintf("skipped (%s)", reason)
		return result
	}

	hookFiles := files
	if hook.FilesCmd != "" {
		cmdFiles, cmdErr := e.runFilesCmd(hook)
		if cmdErr != nil {
			result.Error = cmdErr
			result.Duration = time.Since(start)
			return result
		}
		hookFiles = cmdFiles
	}

	var repoMatchedFiles []string
	if !allFiles {
		repoMatchedFiles = e.filterFiles(hookFiles, hook)
		if len(repoMatchedFiles) == 0 && hook.FilesCmd == "" {
			result.Skipped = true
			result.Success = true
			result.Duration = time.Since(start)
			result.Output = "skipped (no matching files)"
			return result
		}
		if hook.FilesCmd != "" && len(repoMatchedFiles) == 0 {
			result.Skipped = true
			result.Success = true
			result.Duration = time.Since(start)
			result.Output = "skipped (no matching files)"
			return result
		}
	} else {
		repoMatchedFiles = hookFiles
	}

	matchedFiles := repoMatchedFiles
	if hook.Workspace && hook.Root == "" && !allFiles {
		affected := workspace.AffectedPackages(e.workDir, repoMatchedFiles)
		if len(affected) == 0 && len(workspace.DetectPackages(e.workDir)) > 0 {
			result.Skipped = true
			result.Success = true
			result.Duration = time.Since(start)
			result.Output = "skipped (no affected workspace packages)"
			return result
		}
	}
	if hook.Root != "" {
		matchedFiles = rebaseFilesToRoot(repoMatchedFiles, hook.Root)
		if !allFiles && len(matchedFiles) == 0 {
			result.Skipped = true
			result.Success = true
			result.Duration = time.Since(start)
			result.Output = "skipped (no matching files in root)"
			return result
		}
	}

	hookHash := cache.ComputeHookConfigHash(hook, e.opts.Fix)

	if e.opts.UseCache && !e.opts.Force && len(repoMatchedFiles) > 0 {
		absFiles := make([]string, len(repoMatchedFiles))
		for i, f := range repoMatchedFiles {
			absFiles[i] = filepath.Join(e.workDir, f)
		}
		cached, uncached := e.cache.IsCached(hook.Name, absFiles, hookHash)
		if len(uncached) == 0 && len(cached) > 0 {
			result.Skipped = true
			result.Success = true
			result.Duration = time.Since(start)
			result.Output = fmt.Sprintf("cached (%d files)", len(cached))
			return result
		}
	}

	timeout := 5 * time.Minute
	if hook.Timeout != "" {
		if parsed, parseErr := time.ParseDuration(hook.Timeout); parseErr == nil {
			timeout = parsed
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var cmd *exec.Cmd
	workDir := e.workDir
	if hook.Root != "" {
		workDir = filepath.Join(e.workDir, hook.Root)
	}

	if hook.Run != "" {
		runCmdStr := expandPlaceholdersInCommand(hook.Run, matchedFiles, files, e.opts.HookArgs)
		shell := "sh"
		shellArgs := []string{"-c", runCmdStr}
		if runtime.GOOS == "windows" {
			shell = "cmd"
			shellArgs = []string{"/c", runCmdStr}
		}
		cmd = exec.CommandContext(ctx, shell, shellArgs...)
	} else if hook.Script != "" {
		scriptsDir := e.config.ScriptsDir
		if scriptsDir == "" {
			scriptsDir = ".hooks"
		}
		scriptPath := filepath.Join(e.workDir, scriptsDir, hook.Script)
		runner := hook.Runner
		if runner == "" {
			if strings.HasSuffix(hook.Script, ".ps1") {
				runner = "powershell"
			} else {
				runner = "sh"
			}
		}
		cmd = exec.CommandContext(ctx, runner, scriptPath)
	} else if hook.Tool != "" {
		toolPath, err := e.toolMgr.EnsureTool(hook.Tool, e.config.GetTool(hook.Tool))
		if err != nil {
			result.Error = err
			result.Duration = time.Since(start)
			return result
		}
		args := hook.Args
		if e.opts.Fix && len(hook.FixArgs) > 0 {
			args = hook.FixArgs
		}
		expandedArgs := expandPlaceholdersInArgs(args, matchedFiles, files, e.opts.HookArgs)
		cmd = exec.CommandContext(ctx, toolPath, expandedArgs...)
	} else {
		result.Error = fmt.Errorf("hook must have tool, run, or script")
		result.Duration = time.Since(start)
		return result
	}

	configureProcessGroup(cmd)
	cmd.Dir = workDir
	cmd.Env = e.buildEnv(hook)
	if !hook.Interactive && len(e.stdinBytes) > 0 {
		cmd.Stdin = bytes.NewReader(e.stdinBytes)
	}

	var output []byte
	var err error
	if hook.Interactive {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		err = cmd.Run()
	} else if (e.opts.Verbose && !e.opts.Quiet && !e.opts.JSONOutput) || hook.Piped {
		var buf bytes.Buffer
		mw := io.MultiWriter(&buf, os.Stdout)
		cmd.Stdout = mw
		cmd.Stderr = mw
		err = cmd.Run()
		output = buf.Bytes()
	} else {
		output, err = cmd.CombinedOutput()
	}

	result.Duration = time.Since(start)
	result.Output = string(output)

	if ctx.Err() == context.DeadlineExceeded {
		result.Error = fmt.Errorf("timeout after %v", timeout)
		return result
	}

	if err != nil {
		result.Error = err
		if e.opts.UseCache && len(repoMatchedFiles) > 0 {
			absFiles := make([]string, len(repoMatchedFiles))
			for i, f := range repoMatchedFiles {
				absFiles[i] = filepath.Join(e.workDir, f)
			}
			_ = e.cache.Invalidate(hook.Name, absFiles, hookHash) //nolint:errcheck // best-effort cache invalidation
		}
		return result
	}

	if e.effectiveRules != nil {
		if budgetMs, ok := e.effectiveRules.HookTimeBudgetMs[hook.Name]; ok && budgetMs > 0 {
			if result.Duration.Milliseconds() > int64(budgetMs) {
				result.Error = fmt.Errorf("hook exceeded time budget: %dms > %dms", result.Duration.Milliseconds(), budgetMs)
				return result
			}
		}
	}

	if e.opts.Fix && (hook.StageFixed || hook.StageFixedMode != "") && len(repoMatchedFiles) > 0 {
		if hook.StageFixedMode != "prompt" || e.opts.ConfirmStage != nil {
			result.stageFiles = repoMatchedFiles
		}
	}

	result.Success = true

	if e.opts.UseCache && len(repoMatchedFiles) > 0 {
		absFiles := make([]string, len(repoMatchedFiles))
		for i, f := range repoMatchedFiles {
			absFiles[i] = filepath.Join(e.workDir, f)
		}
		_ = e.cache.MarkPassed(hook.Name, absFiles, hookHash) //nolint:errcheck // best-effort cache update
	}

	return result
}

func (e *Executor) runFilesCmd(hook config.Hook) ([]string, error) {
	shell := "sh"
	shellArgs := []string{"-c", hook.FilesCmd}
	if runtime.GOOS == "windows" {
		shell = "cmd"
		shellArgs = []string{"/c", hook.FilesCmd}
	}
	cmd := exec.Command(shell, shellArgs...)
	if hook.Root != "" {
		cmd.Dir = filepath.Join(e.workDir, hook.Root)
	} else {
		cmd.Dir = e.workDir
	}
	cmd.Env = e.buildEnv(hook)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("files_cmd failed for %s: %w", hook.Name, err)
	}
	var res []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if hook.Root != "" {
				line = filepath.ToSlash(filepath.Join(hook.Root, line))
			}
			res = append(res, line)
		}
	}
	return res, nil
}

func rebaseFilesToRoot(files []string, root string) []string {
	cleanRoot := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/")
	if cleanRoot == "." || cleanRoot == "" {
		return files
	}
	prefix := cleanRoot + "/"
	var out []string
	for _, f := range files {
		norm := filepath.ToSlash(f)
		if strings.HasPrefix(norm, prefix) {
			out = append(out, strings.TrimPrefix(norm, prefix))
		}
	}
	return out
}

func expandPlaceholdersInCommand(cmdStr string, matchedFiles, allFiles, hookArgs []string) string {
	quote := func(s string) string {
		if runtime.GOOS == "windows" {
			return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
		}
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	quoteList := func(list []string) string {
		quoted := make([]string, len(list))
		for i, f := range list {
			quoted[i] = quote(f)
		}
		return strings.Join(quoted, " ")
	}
	pairs := []string{
		"{staged_files}", quoteList(matchedFiles),
		"{push_files}", quoteList(matchedFiles),
		"{files}", quoteList(matchedFiles),
		"{all_files}", quoteList(allFiles),
	}
	for i := 0; i < 3; i++ {
		val := ""
		if i < len(hookArgs) {
			val = quote(hookArgs[i])
		}
		pairs = append(pairs, fmt.Sprintf("{%d}", i+1), val)
	}
	return strings.NewReplacer(pairs...).Replace(cmdStr)
}

func expandPlaceholdersInArgs(args, matchedFiles, allFiles, hookArgs []string) []string {
	expanded := make([]string, 0, len(args))
	for _, arg := range args {
		switch arg {
		case "{staged_files}", "{push_files}", "{files}":
			expanded = append(expanded, matchedFiles...)
		case "{all_files}":
			expanded = append(expanded, allFiles...)
		case "{1}", "{2}", "{3}":
			idx := int(arg[1] - '1')
			if idx < len(hookArgs) {
				expanded = append(expanded, hookArgs[idx])
			}
		default:
			expanded = append(expanded, arg)
		}
	}
	return expanded
}

func (e *Executor) buildEnv(hook config.Hook) []string {
	env := make([]string, 0, len(hook.Env))
	if len(hook.PassEnv) > 0 {
		allowed := map[string]bool{
			"PATH": true, "HOME": true, "USER": true,
			"TMPDIR": true, "TEMP": true, "TMP": true,
			"GOPATH": true, "GOROOT": true,
			"SystemRoot": true, "ComSpec": true,
		}
		for _, k := range hook.PassEnv {
			allowed[k] = true
		}
		for _, entry := range os.Environ() {
			if idx := strings.IndexByte(entry, '='); idx > 0 {
				if allowed[entry[:idx]] {
					env = append(env, entry)
				}
			}
		}
	} else {
		env = os.Environ()
	}

	for k, v := range hook.Env {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}

	return env
}

func (e *Executor) filterFiles(files []string, hook config.Hook) []string {
	if hook.Files == "" && hook.Glob == "" && hook.Exclude == "" {
		return files
	}

	var filesRe, excludeRe *regexp.Regexp
	if hook.Files != "" {
		var err error
		filesRe, err = regexp.Compile(hook.Files)
		if err != nil {
			return nil
		}
	}
	if hook.Exclude != "" {
		if re, err := regexp.Compile(hook.Exclude); err == nil {
			excludeRe = re
		}
	}

	matched := make([]string, 0, len(files))
	for _, f := range files {
		if filesRe != nil && !filesRe.MatchString(f) {
			continue
		}

		if hook.Glob != "" && !MatchGlob(hook.Glob, f) {
			continue
		}

		if excludeRe != nil && excludeRe.MatchString(f) {
			continue
		}

		matched = append(matched, f)
	}

	return matched
}

// MatchGlob supports both basename patterns (e.g. "*.go") and recursive "**" path patterns (e.g. "src/**/*.ts").
func MatchGlob(pattern, filePath string) bool {
	pattern = filepath.ToSlash(pattern)
	filePath = filepath.ToSlash(filePath)
	if !strings.Contains(pattern, "/") {
		ok, err := filepath.Match(pattern, filepath.Base(filePath))
		return err == nil && ok
	}
	if !strings.Contains(pattern, "**") {
		ok, err := filepath.Match(pattern, filePath)
		return err == nil && ok
	}
	return matchSegments(strings.Split(pattern, "/"), strings.Split(filePath, "/"))
}

func matchSegments(patSegs, pathSegs []string) bool {
	if len(patSegs) == 0 {
		return len(pathSegs) == 0
	}
	if patSegs[0] == "**" {
		for i := 0; i <= len(pathSegs); i++ {
			if matchSegments(patSegs[1:], pathSegs[i:]) {
				return true
			}
		}
		return false
	}
	if len(pathSegs) == 0 {
		return false
	}
	ok, err := filepath.Match(patSegs[0], pathSegs[0])
	if err != nil || !ok {
		return false
	}
	return matchSegments(patSegs[1:], pathSegs[1:])
}

func PrintResults(results []Result, verbose bool, quiet bool) {
	if quiet {
		return
	}

	green := color.New(color.FgGreen).SprintFunc()
	red := color.New(color.FgRed).SprintFunc()
	yellow := color.New(color.FgYellow).SprintFunc()
	cyan := color.New(color.FgCyan).SprintFunc()

	var totalDuration time.Duration
	passed, failed, skipped := 0, 0, 0

	for _, r := range results {
		totalDuration += r.Duration

		if r.Skipped {
			skipped++
			if verbose {
				fmt.Printf("%s %s (%v) - %s\n", yellow("[SKIP]"), r.Name, r.Duration.Round(time.Millisecond), r.Output)
			}
			continue
		}

		if r.Success {
			passed++
			fmt.Printf("%s %s (%v)\n", green("[PASS]"), r.Name, r.Duration.Round(time.Millisecond))
			if verbose && r.Output != "" {
				fmt.Printf("  Output:\n%s\n", indent(r.Output))
			}
		} else {
			failed++
			fmt.Printf("%s %s (%v)\n", red("[FAIL]"), r.Name, r.Duration.Round(time.Millisecond))
			if r.Error != nil {
				fmt.Printf("  Error: %v\n", r.Error)
			}
			if r.Output != "" {
				fmt.Printf("  Output:\n%s\n", indent(r.Output))
			}
		}
	}

	// Print summary
	if len(results) > 0 {
		fmt.Println()
		summary := fmt.Sprintf("Ran %d hooks in %v", len(results), totalDuration.Round(time.Millisecond))
		if skipped > 0 {
			summary += fmt.Sprintf(" (%d passed, %d failed, %d skipped)", passed, failed, skipped)
		} else {
			summary += fmt.Sprintf(" (%d passed, %d failed)", passed, failed)
		}

		if failed > 0 {
			fmt.Println(red(summary))
		} else {
			fmt.Println(cyan(summary))
		}
	}
}

func PrintPolicyResult(result *policy.EvalResult, quiet bool) {
	if quiet || result == nil {
		return
	}

	green := color.New(color.FgGreen).SprintFunc()
	red := color.New(color.FgRed).SprintFunc()

	if result.Passed {
		fmt.Printf("%s policies\n", green("[PASS]"))
	} else {
		fmt.Printf("%s policies\n", red("[FAIL]"))
		for _, v := range result.Violations {
			fmt.Printf("  ✗ [%s] %s\n", v.Rule, v.Message)
		}
	}
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	return strings.Join(lines, "\n")
}

func PrintResultsJSON(results []Result, policyResult *policy.EvalResult) error {
	type jsonHookResult struct {
		Name       string `json:"name"`
		Success    bool   `json:"success"`
		Skipped    bool   `json:"skipped"`
		DurationMs int64  `json:"duration_ms"`
		Output     string `json:"output,omitempty"`
		Error      string `json:"error,omitempty"`
	}
	payload := struct {
		Passed  bool               `json:"passed"`
		Results []jsonHookResult   `json:"results"`
		Policy  *policy.EvalResult `json:"policy,omitempty"`
	}{
		Passed:  !HasFailure(results) && (policyResult == nil || policyResult.Passed),
		Results: make([]jsonHookResult, len(results)),
		Policy:  policyResult,
	}
	for i, r := range results {
		errStr := ""
		if r.Error != nil {
			errStr = r.Error.Error()
		}
		payload.Results[i] = jsonHookResult{
			Name:       r.Name,
			Success:    r.Success,
			Skipped:    r.Skipped,
			DurationMs: r.Duration.Milliseconds(),
			Output:     r.Output,
			Error:      errStr,
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

func HasFailure(results []Result) bool {
	for _, r := range results {
		if !r.Success && !r.Skipped {
			return true
		}
	}
	return false
}

func ParseSkipEnv() []string {
	skip := os.Getenv("SKIP")
	if skip == "" {
		return nil
	}
	return strings.Split(skip, ",")
}

func (e *Executor) ClearCache() error {
	return e.cache.Clear()
}
