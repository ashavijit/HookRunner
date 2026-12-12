package tool

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ashavijit/hookrunner/internal/config"
)

func TestNewManager(t *testing.T) {
	mgr := NewManager("/tmp/cache")

	if mgr == nil {
		t.Fatal("manager should not be nil")
	}

	if mgr.CacheDir != "/tmp/cache" {
		t.Errorf("expected cache dir /tmp/cache, got %s", mgr.CacheDir)
	}
}

func TestEnsureTool_SystemTool(t *testing.T) {
	mgr := NewManager(t.TempDir())

	path, err := mgr.EnsureTool("go", nil)
	if err != nil {
		t.Skipf("go not found: %v", err)
	}

	if path == "" {
		t.Error("path should not be empty")
	}
}

func TestEnsureTool_NotFound(t *testing.T) {
	mgr := NewManager(t.TempDir())

	_, err := mgr.EnsureTool("nonexistent-tool-12345", nil)
	if err == nil {
		t.Error("expected error for nonexistent tool")
	}
}

func TestEnsureTool_WithConfig_NoURL(t *testing.T) {
	mgr := NewManager(t.TempDir())

	tool := &config.Tool{
		Version: "1.0.0",
		Install: map[string]string{},
	}

	_, err := mgr.EnsureTool("test-tool", tool)
	if err == nil {
		t.Error("expected error for missing URL")
	}
}

func TestGetCachedPath(t *testing.T) {
	mgr := NewManager("/cache")

	path := mgr.getCachedPath("tool", "1.0.0")

	if path == "" {
		t.Error("cached path should not be empty")
	}

	expectedDir := filepath.Join("/cache", "tool-1.0.0")
	// Use strings.HasPrefix instead of deprecated filepath.HasPrefix
	if len(path) < len(expectedDir) || path[:len(expectedDir)] != expectedDir {
		t.Errorf("expected path to start with %s, got %s", expectedDir, path)
	}
}

func TestFindSystemTool(t *testing.T) {
	mgr := NewManager(t.TempDir())

	path, err := mgr.findSystemTool("go")
	if err != nil {
		t.Skipf("go not found: %v", err)
	}

	if path == "" {
		t.Error("path should not be empty")
	}
}

func TestFindSystemTool_NotFound(t *testing.T) {
	mgr := NewManager(t.TempDir())

	_, err := mgr.findSystemTool("nonexistent-tool-xyz-123")
	if err == nil {
		t.Error("expected error for nonexistent tool")
	}
}

func TestExtractTarGz_InvalidFile(t *testing.T) {
	mgr := NewManager(t.TempDir())

	err := mgr.extractTarGz("/nonexistent/file.tar.gz", t.TempDir(), "tool")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func TestExtractZip_InvalidFile(t *testing.T) {
	mgr := NewManager(t.TempDir())

	err := mgr.extractZip("/nonexistent/file.zip", t.TempDir(), "tool")
	if err == nil {
		t.Error("expected error for nonexistent file")
	}
}

func makeTarGz(t *testing.T, name string, content []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "bin/" + name, Mode: 0755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func makeZip(t *testing.T, name string, content []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestEnsureTool_DownloadTarGzAndZip(t *testing.T) {
	binName := "mytool"
	if runtime.GOOS == "windows" {
		binName = "mytool.exe"
	}
	tgzBytes, tgzSum := makeTarGz(t, binName, []byte("#!/bin/sh\necho ok\n"))
	zipBytes, zipSum := makeZip(t, binName, []byte("#!/bin/sh\necho ok\n"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tool.tar.gz":
			_, _ = w.Write(tgzBytes) //nolint:errcheck // test handler
		case "/tool.zip":
			_, _ = w.Write(zipBytes) //nolint:errcheck // test handler
		case "/bad":
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = w.Write([]byte("raw")) //nolint:errcheck // test handler
		}
	}))
	defer srv.Close()

	mgr := NewManager(t.TempDir())
	if !mgr.IsAvailable("go", nil) {
		t.Log("go not in PATH")
	}

	// Valid tar.gz download + checksum + cached hit
	toolCfg := &config.Tool{
		Version:  "1.0.0",
		Checksum: tgzSum,
		Install:  map[string]string{runtime.GOOS: srv.URL + "/tool.tar.gz?token=abc"},
	}
	if !mgr.IsAvailable("mytool", toolCfg) {
		t.Error("expected IsAvailable true when Install URL is present")
	}
	path, err := mgr.EnsureTool("mytool", toolCfg)
	if err != nil {
		t.Fatalf("EnsureTool tar.gz failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected extracted binary at %s: %v", path, err)
	}
	if !mgr.IsAvailable("mytool", toolCfg) {
		t.Error("expected IsAvailable true for cached binary")
	}
	// Cached hit
	if path2, err := mgr.EnsureTool("mytool", toolCfg); err != nil || path2 != path {
		t.Fatalf("expected cached hit, got %s, %v", path2, err)
	}

	// Valid zip download
	zipCfg := &config.Tool{
		Version:  "2.0.0",
		Checksum: zipSum,
		Install:  map[string]string{runtime.GOOS: srv.URL + "/tool.zip"},
	}
	if _, err := mgr.EnsureTool("mytool", zipCfg); err != nil {
		t.Fatalf("EnsureTool zip failed: %v", err)
	}

	// Checksum mismatch
	badSumCfg := &config.Tool{
		Version:  "3.0.0",
		Checksum: "0000",
		Install:  map[string]string{runtime.GOOS: srv.URL + "/tool.tar.gz"},
	}
	if _, err := mgr.EnsureTool("mytool", badSumCfg); err == nil {
		t.Error("expected checksum mismatch error")
	}

	// HTTP 404
	notFoundCfg := &config.Tool{
		Version: "4.0.0",
		Install: map[string]string{runtime.GOOS: srv.URL + "/bad"},
	}
	if _, err := mgr.EnsureTool("mytool", notFoundCfg); err == nil {
		t.Error("expected HTTP 404 error")
	}

	// Unsupported archive
	unsupCfg := &config.Tool{
		Version: "5.0.0",
		Install: map[string]string{runtime.GOOS: srv.URL + "/tool.bin"},
	}
	if _, err := mgr.EnsureTool("mytool", unsupCfg); err == nil {
		t.Error("expected unsupported archive error")
	}

	// Corrupt tar.gz & zip + unreachable URL
	corruptFile := filepath.Join(t.TempDir(), "corrupt")
	if err := os.WriteFile(corruptFile, []byte("not an archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.extractTarGz(corruptFile, t.TempDir(), "mytool"); err == nil {
		t.Error("expected error for corrupt tar.gz")
	}
	if err := mgr.extractZip(corruptFile, t.TempDir(), "mytool"); err == nil {
		t.Error("expected error for corrupt zip")
	}
	if _, err := mgr.EnsureTool("mytool", &config.Tool{Version: "6.0.0", Install: map[string]string{runtime.GOOS: "http://127.0.0.1:1/x.tar.gz"}}); err == nil {
		t.Error("expected connection refused error")
	}
}
