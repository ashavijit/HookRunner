package migrate

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ashavijit/hookrunner/internal/config"
	"github.com/ashavijit/hookrunner/internal/git"
	"gopkg.in/yaml.v3"
)

type lefthookHook struct {
	Commands map[string]lefthookCommand `yaml:"commands"`
	Parallel bool                       `yaml:"parallel"`
	Piped    bool                       `yaml:"piped"`
}

type lefthookCommand struct {
	Run        string            `yaml:"run"`
	Glob       string            `yaml:"glob"`
	Files      string            `yaml:"files"`
	Exclude    string            `yaml:"exclude"`
	Root       string            `yaml:"root"`
	StageFixed bool              `yaml:"stage_fixed"`
	Tags       []string          `yaml:"tags"`
	Env        map[string]string `yaml:"env"`
	Skip       any               `yaml:"skip"`
	Only       any               `yaml:"only"`
}

type preCommitConfig struct {
	Repos []struct {
		Hooks []struct {
			ID     string   `yaml:"id"`
			Name   string   `yaml:"name"`
			Entry  string   `yaml:"entry"`
			Files  string   `yaml:"files"`
			Args   []string `yaml:"args"`
			Stages []string `yaml:"stages"`
		} `yaml:"hooks"`
	} `yaml:"repos"`
}

// DetectAndMigrate finds lefthook, pre-commit, or husky configuration in dir and converts it to HookRunner Config.
func DetectAndMigrate(dir string) (*config.Config, string, error) {
	for _, name := range []string{"lefthook.yml", "lefthook.yaml", ".lefthook.yml", ".lefthook.yaml"} {
		p := filepath.Join(dir, name)
		if data, err := os.ReadFile(p); err == nil {
			cfg, err := FromLefthook(data)
			return cfg, name, err
		}
	}

	pcPath := filepath.Join(dir, ".pre-commit-config.yaml")
	if data, err := os.ReadFile(pcPath); err == nil {
		cfg, err := FromPreCommit(data)
		return cfg, ".pre-commit-config.yaml", err
	}

	huskyDir := filepath.Join(dir, ".husky")
	if info, err := os.Stat(huskyDir); err == nil && info.IsDir() {
		cfg, err := FromHuskyDir(huskyDir)
		return cfg, ".husky", err
	}

	return nil, "", fmt.Errorf("no lefthook.yml, .pre-commit-config.yaml, or .husky/ found in %s", dir)
}

func FromLefthook(data []byte) (*config.Config, error) {
	var raw map[string]yaml.Node
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("invalid lefthook YAML: %w", err)
	}

	cfg := &config.Config{
		Hooks: make(map[string][]config.Hook),
	}

	for key, node := range raw {
		if key == "colors" || key == "min_version" || key == "source_dir" || key == "output" {
			continue
		}
		if key == "extends" {
			if err := node.Decode(&cfg.Extends); err != nil {
				return nil, fmt.Errorf("invalid extends in lefthook YAML: %w", err)
			}
			continue
		}
		var lh lefthookHook
		if err := node.Decode(&lh); err != nil || len(lh.Commands) == 0 {
			continue
		}
		names := make([]string, 0, len(lh.Commands))
		for name := range lh.Commands {
			names = append(names, name)
		}
		sort.Strings(names)

		var prev string
		for _, name := range names {
			c := lh.Commands[name]
			hook := config.Hook{
				Name:       name,
				Run:        c.Run,
				Glob:       c.Glob,
				FilesCmd:   c.Files,
				Exclude:    c.Exclude,
				Root:       c.Root,
				StageFixed: c.StageFixed,
				Tags:       c.Tags,
				Env:        c.Env,
				Piped:      lh.Piped,
				Skip:       stringifyCond(c.Skip),
				Only:       stringifyCond(c.Only),
			}
			if lh.Piped && prev != "" {
				hook.After = prev
			}
			prev = name
			cfg.Hooks[key] = append(cfg.Hooks[key], hook)
		}
	}

	return cfg, nil
}

func stringifyCond(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case []any:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, ",")
	default:
		return ""
	}
}

func FromPreCommit(data []byte) (*config.Config, error) {
	var pc preCommitConfig
	if err := yaml.Unmarshal(data, &pc); err != nil {
		return nil, fmt.Errorf("invalid .pre-commit-config.yaml: %w", err)
	}

	cfg := &config.Config{
		Hooks: make(map[string][]config.Hook),
	}

	for _, repo := range pc.Repos {
		for _, h := range repo.Hooks {
			name := h.Name
			if name == "" {
				name = h.ID
			}
			tool := h.Entry
			if tool == "" {
				tool = h.ID
			}
			hook := config.Hook{
				Name:  name,
				Tool:  tool,
				Args:  h.Args,
				Files: h.Files,
			}
			stages := h.Stages
			if len(stages) == 0 {
				stages = []string{"pre-commit"}
			}
			for _, stage := range stages {
				cfg.Hooks[stage] = append(cfg.Hooks[stage], hook)
			}
		}
	}

	return cfg, nil
}

func FromHuskyDir(huskyDir string) (*config.Config, error) {
	cfg := &config.Config{
		Hooks: make(map[string][]config.Hook),
	}

	for _, hookType := range git.AllHookTypes {
		p := filepath.Join(huskyDir, hookType)
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var lines []string
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.Contains(trimmed, "husky.sh") {
				continue
			}
			lines = append(lines, trimmed)
		}
		if len(lines) == 0 {
			continue
		}
		cfg.Hooks[hookType] = append(cfg.Hooks[hookType], config.Hook{
			Name: hookType,
			Run:  strings.Join(lines, " && "),
		})
	}

	if len(cfg.Hooks) == 0 {
		return nil, fmt.Errorf("no husky hook scripts found in %s", huskyDir)
	}
	return cfg, nil
}
