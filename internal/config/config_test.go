package config

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_YAML(t *testing.T) {
	dir := t.TempDir()
	content := `
hooks:
  pre-commit:
    - name: test
      tool: go
      args: ["test"]
`
	//nolint:gosec // G306: Test file, permissions not a concern
	err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}

	cfg, path, err := Load(dir)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg == nil {
		t.Fatal("config is nil")
	}

	if !filepath.IsAbs(path) {
		t.Error("path should be absolute")
	}

	hooks := cfg.GetHooks("pre-commit")
	if len(hooks) != 1 {
		t.Errorf("expected 1 hook, got %d", len(hooks))
	}

	if hooks[0].Name != "test" {
		t.Errorf("expected hook name 'test', got '%s'", hooks[0].Name)
	}
}

func TestLoad_JSON(t *testing.T) {
	dir := t.TempDir()
	content := `{
  "hooks": {
    "pre-commit": [
      {"name": "test", "tool": "go", "args": ["test"]}
    ]
  }
}`
	//nolint:gosec // G306: Test file, permissions not a concern
	err := os.WriteFile(filepath.Join(dir, "hooks.json"), []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load(dir)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	hooks := cfg.GetHooks("pre-commit")
	if len(hooks) != 1 {
		t.Errorf("expected 1 hook, got %d", len(hooks))
	}
}

func TestLoad_NotFound(t *testing.T) {
	dir := t.TempDir()

	_, _, err := Load(dir)
	if err == nil {
		t.Error("expected error for missing config")
	}
}

func TestLoad_WithPolicies(t *testing.T) {
	dir := t.TempDir()
	content := `
policies:
  type: raw
  policies:
    - url: https://example.com/policy.yaml
  localPolicies:
    - name: commit-style
      version: local
      rules:
        commit_message:
          regex: "^feat:"

hooks:
  pre-commit:
    - name: test
      tool: go
`
	//nolint:gosec // G306: Test file, permissions not a concern
	err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(content), 0644)
	if err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load(dir)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg.Policies == nil {
		t.Fatal("policies is nil")
	}

	if cfg.Policies.Type != "raw" {
		t.Errorf("expected type raw, got %s", cfg.Policies.Type)
	}

	if len(cfg.Policies.Policies) != 1 {
		t.Errorf("expected 1 policy URL, got %d", len(cfg.Policies.Policies))
	}

	if len(cfg.Policies.LocalPolicies) != 1 {
		t.Error("expected 1 local policy")
	}

	if !cfg.HasRemotePolicies() {
		t.Error("expected HasRemotePolicies to return true")
	}

	urls := cfg.GetPolicyURLs()
	if len(urls) != 1 || urls[0] != "https://example.com/policy.yaml" {
		t.Errorf("unexpected URLs: %v", urls)
	}
}

func TestGetHooks_Empty(t *testing.T) {
	cfg := &Config{}

	hooks := cfg.GetHooks("pre-commit")
	if hooks != nil {
		t.Error("expected nil for empty config")
	}
}

func TestGetTool(t *testing.T) {
	cfg := &Config{
		Tools: map[string]Tool{
			"lint": {Version: "1.0.0"},
		},
	}

	tool := cfg.GetTool("lint")
	if tool == nil {
		t.Fatal("expected tool to be found")
	}

	if tool.Version != "1.0.0" {
		t.Errorf("expected version 1.0.0, got %s", tool.Version)
	}

	tool = cfg.GetTool("nonexistent")
	if tool != nil {
		t.Error("expected nil for nonexistent tool")
	}
}

func TestGetTool_Empty(t *testing.T) {
	cfg := &Config{}

	tool := cfg.GetTool("lint")
	if tool != nil {
		t.Error("expected nil for empty tools")
	}
}

func TestDefaultConfig(t *testing.T) {
	content := DefaultConfig()

	if content == "" {
		t.Error("default config should not be empty")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(dir)
	if err != nil {
		t.Fatalf("DefaultConfig should produce valid YAML: %v", err)
	}
	if cfg.Policies == nil || len(cfg.Policies.LocalPolicies) != 1 {
		t.Fatalf("expected 1 local policy in DefaultConfig, got %+v", cfg.Policies)
	}
}

func TestLoad_ExtendsAndLocalOverride(t *testing.T) {
	dir := t.TempDir()
	base := `
tools:
  lint:
    version: "1.0.0"
hooks:
  pre-commit:
    - name: fmt
      run: echo fmt
`
	main := `
extends:
  - base.yaml
hooks:
  pre-commit:
    - name: fmt
      run: echo fmt-override
    - name: vet
      run: echo vet
`
	local := `
parallel: true
scripts_dir: .scripts
exclude_tags: [slow]
tools:
  extra:
    version: "2.0.0"
policies:
  type: raw
  localPolicies:
    - name: local-p
      rules:
        max_files_changed: 5
hooks:
  pre-commit:
    - name: local-hook
      run: echo local
`
	if err := os.WriteFile(filepath.Join(dir, "base.yaml"), []byte(base), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks.yaml"), []byte(main), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks-local.yaml"), []byte(local), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.Parallel || cfg.ScriptsDir != ".scripts" || len(cfg.ExcludeTags) != 1 {
		t.Errorf("local override not merged: %+v", cfg)
	}
	if cfg.GetTool("lint") == nil || cfg.GetTool("extra") == nil {
		t.Errorf("expected both base and local tools, got %+v", cfg.Tools)
	}
	hooks := cfg.GetHooks("pre-commit")
	if len(hooks) != 3 || hooks[0].Run != "echo fmt-override" {
		t.Errorf("unexpected merged hooks: %+v", hooks)
	}

	// Invalid YAML and unsupported extension
	if wErr := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("hooks:\n  - [unclosed"), 0600); wErr != nil {
		t.Fatal(wErr)
	}
	if _, loadErr := loadFile(filepath.Join(dir, "bad.yaml")); loadErr == nil {
		t.Error("expected YAML error")
	}
	if wErr := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{bad"), 0600); wErr != nil {
		t.Fatal(wErr)
	}
	if _, loadErr := loadFile(filepath.Join(dir, "bad.json")); loadErr == nil {
		t.Error("expected JSON error")
	}
	if _, loadErr := loadFile(filepath.Join(dir, "bad.txt")); loadErr == nil {
		t.Error("expected unsupported format error")
	}

	// Extends missing file & local invalid file warning
	extErrDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(extErrDir, "hooks.yaml"), []byte("extends:\n  - missing.yaml\n"), 0600); wErr != nil {
		t.Fatal(wErr)
	}
	if _, _, loadErr := Load(extErrDir); loadErr == nil {
		t.Error("expected error for missing extended config")
	}
	localWarnDir := t.TempDir()
	if wErr := os.WriteFile(filepath.Join(localWarnDir, "hooks.yaml"), []byte("hooks:\n  pre-commit:\n    - name: a\n      run: echo a\n"), 0600); wErr != nil {
		t.Fatal(wErr)
	}
	if wErr := os.WriteFile(filepath.Join(localWarnDir, "hooks-local.yaml"), []byte("hooks:\n  - [bad"), 0600); wErr != nil {
		t.Fatal(wErr)
	}
	if cfg2, _, loadErr := Load(localWarnDir); loadErr != nil || cfg2 == nil {
		t.Errorf("expected Load to succeed with warning on bad local override: %v", loadErr)
	}

	// Remote extends via loadRemoteConfig + cache fallback
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hooks:\n  pre-commit:\n    - name: rem\n      run: echo rem\n")) //nolint:errcheck // test handler
	}))
	defer srv.Close()
	remDir := t.TempDir()
	remCfg, err := loadRemoteConfig(srv.URL+"/base.yaml", remDir)
	if err != nil || len(remCfg.GetHooks("pre-commit")) != 1 {
		t.Fatalf("loadRemoteConfig failed: %v, %+v", err, remCfg)
	}
	srv.Close()
	// Fallback to disk cache when server is closed
	if cachedCfg, cacheErr := loadRemoteConfig(srv.URL+"/base.yaml", remDir); cacheErr != nil || len(cachedCfg.GetHooks("pre-commit")) != 1 {
		t.Fatalf("loadRemoteConfig cache fallback failed: %v, %+v", cacheErr, cachedCfg)
	}
	// JSON remote config + HTTP 404 without cache
	jsonSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/404" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"hooks":{"pre-commit":[{"name":"j","run":"echo j"}]}}`)) //nolint:errcheck // test handler
	}))
	defer jsonSrv.Close()
	if jCfg, jErr := loadRemoteConfig(jsonSrv.URL+"/j.json", remDir); jErr != nil || len(jCfg.GetHooks("pre-commit")) != 1 {
		t.Fatalf("loadRemoteConfig JSON failed: %v, %+v", jErr, jCfg)
	}
	if _, notFoundErr := loadRemoteConfig(jsonSrv.URL+"/404", remDir); notFoundErr == nil {
		t.Error("expected 404 error for uncached remote config")
	}
}
