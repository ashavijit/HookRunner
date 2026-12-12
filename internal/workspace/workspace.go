package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// DetectPackages returns workspace package root directories relative to workDir.
func DetectPackages(workDir string) []string {
	seen := make(map[string]bool)
	add := func(p string) {
		p = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(p)), "/")
		if p == "" || p == "." {
			return
		}
		seen[p] = true
	}

	// 1. go.work
	if data, err := os.ReadFile(filepath.Join(workDir, "go.work")); err == nil {
		for _, p := range parseGoWork(string(data)) {
			add(p)
		}
	}

	// 2. pnpm-workspace.yaml
	if data, err := os.ReadFile(filepath.Join(workDir, "pnpm-workspace.yaml")); err == nil {
		var pw struct {
			Packages []string `yaml:"packages"`
		}
		if yaml.Unmarshal(data, &pw) == nil {
			for _, pat := range pw.Packages {
				for _, m := range expandWorkspacePattern(workDir, pat) {
					add(m)
				}
			}
		}
	}

	// 3. package.json workspaces
	if data, err := os.ReadFile(filepath.Join(workDir, "package.json")); err == nil {
		var pkg struct {
			Workspaces any `json:"workspaces"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			for _, pat := range extractWorkspaces(pkg.Workspaces) {
				for _, m := range expandWorkspacePattern(workDir, pat) {
					add(m)
				}
			}
		}
	}

	// 4. Cargo.toml [workspace] members
	if data, err := os.ReadFile(filepath.Join(workDir, "Cargo.toml")); err == nil {
		for _, pat := range parseCargoMembers(string(data)) {
			for _, m := range expandWorkspacePattern(workDir, pat) {
				add(m)
			}
		}
	}

	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// AffectedPackages returns the subset of detected workspace packages touched by files.
func AffectedPackages(workDir string, files []string) []string {
	pkgs := DetectPackages(workDir)
	if len(pkgs) == 0 {
		return nil
	}
	var affected []string
	for _, pkg := range pkgs {
		prefix := pkg + "/"
		for _, f := range files {
			norm := filepath.ToSlash(f)
			if norm == pkg || strings.HasPrefix(norm, prefix) {
				affected = append(affected, pkg)
				break
			}
		}
	}
	return affected
}

func expandWorkspacePattern(workDir, pattern string) []string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || strings.HasPrefix(pattern, "!") {
		return nil
	}
	matches, err := filepath.Glob(filepath.Join(workDir, filepath.FromSlash(pattern)))
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		info, statErr := os.Stat(m)
		if statErr == nil && info.IsDir() {
			if rel, relErr := filepath.Rel(workDir, m); relErr == nil {
				out = append(out, filepath.ToSlash(rel))
			}
		}
	}
	return out
}

func extractWorkspaces(raw any) []string {
	switch v := raw.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case map[string]any:
		if pkgs, ok := v["packages"]; ok {
			return extractWorkspaces(pkgs)
		}
	}
	return nil
}

func parseGoWork(content string) []string {
	var out []string
	inUse := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "use (") {
			inUse = true
			continue
		}
		if inUse && trimmed == ")" {
			inUse = false
			continue
		}
		if inUse {
			out = append(out, strings.Trim(trimmed, `"`))
		} else if strings.HasPrefix(trimmed, "use ") {
			p := strings.TrimSpace(strings.TrimPrefix(trimmed, "use "))
			out = append(out, strings.Trim(p, `"`))
		}
	}
	return out
}

func parseCargoMembers(content string) []string {
	var out []string
	inMembers := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "members") && strings.Contains(trimmed, "[") {
			inMembers = true
			if idx := strings.Index(trimmed, "["); idx >= 0 {
				trimmed = trimmed[idx+1:]
			}
		}
		if !inMembers {
			continue
		}
		end := false
		if idx := strings.Index(trimmed, "]"); idx >= 0 {
			trimmed = trimmed[:idx]
			end = true
		}
		for _, part := range strings.Split(trimmed, ",") {
			p := strings.TrimSpace(strings.Trim(strings.TrimSpace(part), `"'`))
			if p != "" {
				out = append(out, p)
			}
		}
		if end {
			break
		}
	}
	return out
}
