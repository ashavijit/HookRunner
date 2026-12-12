package tool

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/ashavijit/hookrunner/internal/config"
)

type Manager struct {
	CacheDir string
	client   *http.Client
}

func NewManager(cacheDir string) *Manager {
	return &Manager{
		CacheDir: cacheDir,
		client:   &http.Client{Timeout: 60 * time.Second},
	}
}

// IsAvailable checks whether a tool is cached or present in PATH without downloading it.
func (m *Manager) IsAvailable(name string, tool *config.Tool) bool {
	if tool == nil {
		_, err := m.findSystemTool(name)
		return err == nil
	}
	if _, err := os.Stat(m.getCachedPath(name, tool.Version)); err == nil {
		return true
	}
	return tool.Install[runtime.GOOS] != ""
}

func (m *Manager) EnsureTool(name string, tool *config.Tool) (string, error) {
	if tool == nil {
		return m.findSystemTool(name)
	}

	cachedPath := m.getCachedPath(name, tool.Version)
	if _, err := os.Stat(cachedPath); err == nil {
		return cachedPath, nil
	}

	rawURL := tool.Install[runtime.GOOS]
	if rawURL == "" {
		return "", fmt.Errorf("no download URL for %s on %s", name, runtime.GOOS)
	}

	if err := m.downloadAndExtract(name, tool.Version, rawURL, tool.Checksum); err != nil {
		return "", err
	}

	if _, err := os.Stat(cachedPath); err != nil {
		return "", fmt.Errorf("tool binary %s not found after extracting %s", cachedPath, rawURL)
	}

	return cachedPath, nil
}

func (m *Manager) findSystemTool(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("tool %s not found in PATH", name)
	}
	return path, nil
}

func (m *Manager) getCachedPath(name, version string) string {
	binName := name
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	return filepath.Join(m.CacheDir, fmt.Sprintf("%s-%s", name, version), binName)
}

func (m *Manager) downloadAndExtract(name, version, rawURL, checksum string) error {
	if m.client == nil {
		m.client = &http.Client{Timeout: 60 * time.Second}
	}
	//nolint:gosec // G107: URL is from trusted config file
	resp, err := m.client.Get(rawURL)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	tmpFile, err := os.CreateTemp("", "hookrunner-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmpFile.Name())
	defer tmpFile.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(tmpFile, hasher)
	if _, err := io.Copy(writer, resp.Body); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	if checksum != "" {
		got := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(got, strings.TrimSpace(checksum)) {
			return fmt.Errorf("checksum mismatch: expected %s, got %s", checksum, got)
		}
	}

	destDir := filepath.Join(m.CacheDir, fmt.Sprintf("%s-%s", name, version))
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("failed to create cache dir: %w", err)
	}

	urlPath := rawURL
	if parsed, parseErr := url.Parse(rawURL); parseErr == nil && parsed.Path != "" {
		urlPath = parsed.Path
	}

	if strings.HasSuffix(urlPath, ".tar.gz") || strings.HasSuffix(urlPath, ".tgz") {
		return m.extractTarGz(tmpFile.Name(), destDir, name)
	} else if strings.HasSuffix(urlPath, ".zip") {
		return m.extractZip(tmpFile.Name(), destDir, name)
	}

	return fmt.Errorf("unsupported archive format for %s", urlPath)
}

func matchesToolBinary(baseName, toolName string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(baseName, toolName+".exe") || strings.EqualFold(baseName, toolName)
	}
	return baseName == toolName
}

func (m *Manager) extractTarGz(src, dest, toolName string) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()

	gzr, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		if header.Typeflag != tar.TypeReg {
			continue
		}

		baseName := filepath.Base(header.Name)
		if matchesToolBinary(baseName, toolName) {
			destPath := filepath.Join(dest, baseName)
			outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY, 0755)
			if err != nil {
				return err
			}
			//nolint:gosec // G110: Trusted archive from configured URLs
			if _, err := io.Copy(outFile, tr); err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		}
	}
	return nil
}

func (m *Manager) extractZip(src, dest, toolName string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}

		baseName := filepath.Base(f.Name)
		if matchesToolBinary(baseName, toolName) {
			destPath := filepath.Join(dest, baseName)
			rc, err := f.Open()
			if err != nil {
				return err
			}

			outFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY, 0755)
			if err != nil {
				rc.Close()
				return err
			}

			//nolint:gosec // G110: Trusted archive from configured URLs
			_, err = io.Copy(outFile, rc)
			outFile.Close()
			rc.Close()
			if err != nil {
				return err
			}
		}
	}
	return nil
}
