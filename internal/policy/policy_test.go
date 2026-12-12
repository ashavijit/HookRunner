package policy

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashavijit/hookrunner/internal/config"
)

func TestPolicyRules_Merge(t *testing.T) {
	base := PolicyRules{
		MaxFilesChanged:   10,
		ForbidDirectories: []string{"vendor/"},
	}
	overlay := PolicyRules{
		MaxFilesChanged:   20,
		ForbidDirectories: []string{"generated/"},
	}

	result := base.Merge(overlay)

	if result.MaxFilesChanged != 20 {
		t.Errorf("expected 20, got %d", result.MaxFilesChanged)
	}
	if len(result.ForbidDirectories) != 2 {
		t.Errorf("expected 2 dirs, got %d", len(result.ForbidDirectories))
	}
}

func TestPolicyRules_MergeCommitMessage(t *testing.T) {
	base := PolicyRules{
		CommitMessage: &CommitMessageRule{
			Regex: "^feat:",
		},
	}
	overlay := PolicyRules{
		CommitMessage: &CommitMessageRule{
			Error: "commit must start with feat:",
		},
	}

	result := base.Merge(overlay)

	if result.CommitMessage == nil {
		t.Fatal("commit message should not be nil")
	}
	if result.CommitMessage.Regex != "^feat:" {
		t.Error("regex should be preserved")
	}
	if result.CommitMessage.Error != "commit must start with feat:" {
		t.Error("error should be set from overlay")
	}
}

func TestPolicyRules_MergeNoDuplicates(t *testing.T) {
	base := PolicyRules{
		ForbidFiles: []string{"\\.env$"},
	}
	overlay := PolicyRules{
		ForbidFiles: []string{"\\.env$", "\\.secret$"},
	}

	result := base.Merge(overlay)

	if len(result.ForbidFiles) != 2 {
		t.Errorf("expected 2 unique files, got %d: %v", len(result.ForbidFiles), result.ForbidFiles)
	}
}

func TestRemotePolicy_Identifier(t *testing.T) {
	tests := []struct {
		name   string
		policy RemotePolicy
		want   string
	}{
		{"with version", RemotePolicy{Name: "security", Version: "1.0"}, "security@1.0"},
		{"no version", RemotePolicy{Name: "basic"}, "basic"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.policy.Identifier(); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestEvaluate_MaxFilesChanged(t *testing.T) {
	rules := &PolicyRules{MaxFilesChanged: 3}
	files := []string{"a.go", "b.go", "c.go", "d.go"}

	result := Evaluate(rules, files, "")

	if result.Passed {
		t.Error("expected failure for too many files")
	}
	if len(result.Violations) != 1 {
		t.Errorf("expected 1 violation, got %d", len(result.Violations))
	}
}

func TestEvaluate_ForbidDirectories(t *testing.T) {
	rules := &PolicyRules{ForbidDirectories: []string{"vendor/"}}
	files := []string{"main.go", "vendor/lib.go"}

	result := Evaluate(rules, files, "")

	if result.Passed {
		t.Error("expected failure for forbidden directory")
	}
}

func TestEvaluate_CommitMessageRegex(t *testing.T) {
	rules := &PolicyRules{
		CommitMessage: &CommitMessageRule{Regex: "^(feat|fix):"},
	}

	result := Evaluate(rules, nil, "invalid message")
	if result.Passed {
		t.Error("expected failure for invalid commit message")
	}

	result = Evaluate(rules, nil, "feat: add feature")
	if !result.Passed {
		t.Error("expected pass for valid commit message")
	}
}

func TestEvaluate_NilRules(t *testing.T) {
	result := Evaluate(nil, []string{"a.go"}, "msg")
	if !result.Passed {
		t.Error("nil rules should pass")
	}
}

func TestValidatePolicy(t *testing.T) {
	valid := &RemotePolicy{Name: "test"}
	if err := ValidatePolicy(valid); err != nil {
		t.Errorf("valid policy should pass: %v", err)
	}

	invalid := &RemotePolicy{}
	if err := ValidatePolicy(invalid); err == nil {
		t.Error("invalid policy should fail")
	}
}

func TestParseRemotePolicy(t *testing.T) {
	yaml := []byte("name: test\nversion: \"1.0\"\nrules:\n  max_files_changed: 10\n")
	policy, err := ParseRemotePolicy(yaml)
	if err != nil {
		t.Fatalf("ParseRemotePolicy failed: %v", err)
	}
	if policy.Name != "test" {
		t.Errorf("got name %s, want test", policy.Name)
	}
	if policy.Rules.MaxFilesChanged != 10 {
		t.Errorf("got max_files_changed %d, want 10", policy.Rules.MaxFilesChanged)
	}
}

func TestEvaluateInDir_AllRules(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret.go"), []byte("package main\nconst k = \"AKIA1234567890ABCDEF\"\n// TODO: fix"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("password=12345"), 0600); err != nil {
		t.Fatal(err)
	}

	rules := &PolicyRules{
		ForbidFiles:          []string{`\.bin$`},
		ForbidFileExtensions: []string{".exe"},
		RequiredFiles:        []string{"README.md"},
		MaxFileSizeKB:        1,
		ForbidFileContent:    []ForbiddenContentPattern{{Pattern: "TODO", Description: "no todo"}},
		RegexBlock:           []string{"AKIA[0-9A-Z]{16}", "(?i)password="},
		ExcludeExtensions:    []string{".md"},
		CommitMessage:        &CommitMessageRule{Regex: "^feat:", Error: "must start with feat:"},
	}

	res := EvaluateInDir(rules, dir, []string{"secret.go", "big.bin", "bad.exe", "notes.md"}, "bad msg")
	if res.Passed {
		t.Fatal("expected policy evaluation to fail")
	}
	s := res.String()
	if !strings.Contains(s, "forbid_files") || !strings.Contains(s, "secret_detected") || !strings.Contains(s, "commit_message") {
		t.Errorf("unexpected EvalResult.String(): %s", s)
	}
	if strings.Contains(s, "notes.md") {
		t.Errorf("excluded extension .md should not trigger content/secret violation: %s", s)
	}
}

func TestFromConfigPolicies_AndRegistry(t *testing.T) {
	p := &config.Policies{
		Type: "raw",
		LocalPolicies: []config.LocalPolicy{{
			Name:    "lp",
			Version: "",
			Rules: config.PolicyRules{
				MaxFilesChanged:   5,
				ExcludeExtensions: []string{".md"},
				RegexBlock:        []string{"AKIA[0-9A-Z]{16}"},
				CommitMessage:     &config.CommitMessageRule{Regex: "^feat:"},
				ForbidFileContent: []config.ForbiddenContentPattern{{Pattern: "FIXME"}},
			},
		}},
	}
	uc := FromConfigPolicies(p)
	if uc == nil || len(uc.LocalPolicies) != 1 || len(uc.LocalPolicies[0].Rules.ExcludeExtensions) != 1 {
		t.Fatalf("unexpected FromConfigPolicies output: %+v", uc)
	}
	lp := uc.LocalPolicies[0]
	if err := ValidateLocalPolicy(&lp); err != nil || lp.Identifier() != "lp@local" {
		t.Errorf("ValidateLocalPolicy / Identifier failed: %v, %s", err, lp.Identifier())
	}

	reg := NewRegistry(t.TempDir(), t.TempDir())
	merged, err := reg.Load(uc)
	if err != nil || merged == nil || merged.EffectiveRules.MaxFilesChanged != 5 {
		t.Fatalf("Registry.Load failed: %v, %+v", err, merged)
	}
	if err := reg.Refresh(uc); err != nil {
		t.Fatalf("Registry.Refresh failed: %v", err)
	}
	if err := reg.ClearCache(); err != nil {
		t.Fatalf("Registry.ClearCache failed: %v", err)
	}
}

func TestFetcher_WithHTTPTest(t *testing.T) {
	etag := `"v1"`
	calls := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method == http.MethodHead && r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", etag)
		_, _ = w.Write([]byte("name: remote-sec\nversion: \"1.0\"\nrules:\n  max_files_changed: 10\n")) //nolint:errcheck // test handler
	}))
	defer srv.Close()

	f := NewFetcher(t.TempDir())
	f.client = srv.Client()

	// HTTP rejected
	if _, err := f.LoadPolicy("http://example.com/p.yaml"); err == nil {
		t.Error("expected HTTPS required error")
	}

	// First fetch from network -> saves to memory & disk
	pol, err := f.LoadPolicy(srv.URL + "/p.yaml")
	if err != nil || pol.Name != "remote-sec" {
		t.Fatalf("LoadPolicy failed: %v, %+v", err, pol)
	}

	// Second fetch hits memory cache
	if _, loadErr := f.LoadPolicy(srv.URL + "/p.yaml"); loadErr != nil {
		t.Fatalf("memory cache fetch failed: %v", loadErr)
	}

	// New fetcher hits disk cache + ETag 304
	f2 := NewFetcher(filepath.Dir(f.cache.dir))
	f2.client = srv.Client()
	pol2, err := f2.LoadPolicy(srv.URL + "/p.yaml")
	if err != nil || pol2.Name != "remote-sec" {
		t.Fatalf("disk+ETag fetch failed: %v", err)
	}

	// Network error falls back to stale disk cache
	srv.Close()
	f3 := NewFetcher(filepath.Dir(f.cache.dir))
	if pol3, loadErr := f3.LoadPolicy(srv.URL + "/p.yaml"); loadErr != nil || pol3.Name != "remote-sec" {
		t.Fatalf("expected stale disk fallback, got err=%v pol=%+v", loadErr, pol3)
	}

	// ValidatePolicy edge cases & Merge coverage
	pID := &RemotePolicy{ID: "my-id", Version: "1.2.3"}
	if valErr := ValidatePolicy(pID); valErr != nil || pID.Name != "my-id" {
		t.Errorf("expected ID fallback, got err=%v name=%s", valErr, pID.Name)
	}
	if valErr := ValidatePolicy(&RemotePolicy{Name: "x", Version: "bad-ver"}); valErr == nil {
		t.Error("expected invalid semver error")
	}
	if valErr := ValidateLocalPolicy(&LocalPolicy{}); valErr == nil {
		t.Error("expected missing name error")
	}

	m := (&PolicyRules{}).Merge(PolicyRules{
		MaxFileSizeKB:    100,
		MaxParallelHooks: 4,
		HookTimeBudgetMs: map[string]int{"lint": 500},
	})
	if m.MaxFileSizeKB != 100 || m.MaxParallelHooks != 4 || m.HookTimeBudgetMs["lint"] != 500 {
		t.Errorf("unexpected Merge result: %+v", m)
	}

	// JSON & invalid remote policy parsing, Registry nil/error, fallback secret desc
	if p, parseErr := ParseRemotePolicy([]byte(`{"name":"j"}`)); parseErr != nil || p.Name != "j" {
		t.Errorf("JSON ParseRemotePolicy failed: %v, %+v", parseErr, p)
	}
	if _, parseErr := ParseRemotePolicy([]byte(`{invalid`)); parseErr == nil {
		t.Error("expected invalid policy format error")
	}
	reg := NewRegistry(t.TempDir(), t.TempDir())
	if merged, loadErr := reg.Load(nil); loadErr != nil || merged != nil {
		t.Errorf("expected nil for nil config: %v, %+v", loadErr, merged)
	}
	if _, loadErr := reg.Load(&UserConfig{Policies: []PolicyRef{{URL: "http://bad"}}}); loadErr == nil {
		t.Error("expected error for http policy URL")
	}
	if got := describeSecretPattern("custom-pattern"); got != "Potential secret/credential detected" {
		t.Errorf("unexpected fallback secret description: %s", got)
	}

	// RemotePolicy.Identifier without version & checkNotModified with empty etag
	if got := (&RemotePolicy{Name: "p"}).Identifier(); got != "p" {
		t.Errorf("expected 'p', got %s", got)
	}
	f4 := NewFetcher(t.TempDir())
	if ok, modErr := f4.checkNotModified("https://example.com", ""); modErr != nil || ok {
		t.Errorf("expected false, nil for empty etag: ok=%v err=%v", ok, modErr)
	}
	if clrErr := f4.ClearCache(); clrErr != nil {
		t.Errorf("ClearCache failed: %v", clrErr)
	}

	// Oversized policy rejected
	bigSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, maxPolicySizeBytes+10)) //nolint:errcheck // test handler
	}))
	defer bigSrv.Close()
	f5 := NewFetcher(t.TempDir())
	f5.client = bigSrv.Client()
	if _, loadErr := f5.LoadPolicy(bigSrv.URL + "/big.yaml"); loadErr == nil {
		t.Error("expected oversized policy error")
	}
	if FromConfigPolicies(nil) != nil {
		t.Error("expected nil for nil policies")
	}

	// Registry.Load & Refresh with live TLS server
	regSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("name: reg-pol\nversion: \"1.0\"\nrules:\n  max_files_changed: 7\n")) //nolint:errcheck // test handler
	}))
	defer regSrv.Close()
	reg2 := NewRegistry(t.TempDir(), t.TempDir())
	reg2.fetcher.client = regSrv.Client()
	uc := &UserConfig{Type: "raw", Policies: []PolicyRef{{URL: regSrv.URL + "/r.yaml"}}}
	if m2, loadErr := reg2.Load(uc); loadErr != nil || m2.EffectiveRules.MaxFilesChanged != 7 {
		t.Fatalf("Registry.Load remote failed: %v, %+v", loadErr, m2)
	}
	if refErr := reg2.Refresh(uc); refErr != nil {
		t.Fatalf("Registry.Refresh remote failed: %v", refErr)
	}

	// Entropy scanning + SARIF output
	entDir := t.TempDir()
	// High-entropy 32-char token
	if writeErr := os.WriteFile(filepath.Join(entDir, "cfg.txt"), []byte("token=aB9xK2mP7qR4vZ8nL1wY6cF3jH5tD0sG"), 0600); writeErr != nil {
		t.Fatal(writeErr)
	}
	entRes := EvaluateInDir(&PolicyRules{EnableEntropyScan: true, EntropyThreshold: 4.0}, entDir, []string{"cfg.txt"}, "")
	if entRes.Passed || len(entRes.Violations) == 0 || entRes.Violations[0].Rule != "high_entropy_secret" {
		t.Fatalf("expected high_entropy_secret violation, got %+v", entRes)
	}
	sarif, sarifErr := entRes.ToSARIF()
	if sarifErr != nil || !strings.Contains(string(sarif), "high_entropy_secret") {
		t.Fatalf("ToSARIF failed: err=%v sarif=%s", sarifErr, string(sarif))
	}
	if ShannonEntropy("") != 0 {
		t.Error("expected 0 entropy for empty string")
	}
}
