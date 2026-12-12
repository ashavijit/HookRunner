package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ashavijit/hookrunner/internal/config"
)

type Cache struct {
	dir string
}

func New(workDir string) *Cache {
	return &Cache{
		dir: filepath.Join(workDir, ".hookrunner", "cache"),
	}
}

func (c *Cache) IsCached(hookName string, files []string, hookHash string) (cached, uncached []string) {
	for _, file := range files {
		fileHash, err := computeFileHash(file)
		if err != nil {
			uncached = append(uncached, file)
			continue
		}

		cacheKey := computeCacheKey(fileHash, hookHash)
		cachePath := c.getCachePath(hookName, cacheKey)

		if _, err := os.Stat(cachePath); err == nil {
			cached = append(cached, file)
		} else {
			uncached = append(uncached, file)
		}
	}
	return
}

func (c *Cache) MarkPassed(hookName string, files []string, hookHash string) error {
	hookDir := filepath.Join(c.dir, sanitizeName(hookName))
	if err := os.MkdirAll(hookDir, 0755); err != nil {
		return err
	}

	for _, file := range files {
		fileHash, err := computeFileHash(file)
		if err != nil {
			continue
		}

		cacheKey := computeCacheKey(fileHash, hookHash)
		cachePath := c.getCachePath(hookName, cacheKey)

		tmpFile, err := os.CreateTemp(hookDir, ".tmp-*")
		if err != nil {
			return err
		}
		tmpName := tmpFile.Name()
		if err := tmpFile.Close(); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err := os.Rename(tmpName, cachePath); err != nil {
			_ = os.Remove(tmpName)
			return err
		}
	}
	return nil
}

func (c *Cache) Invalidate(hookName string, files []string, hookHash string) error {
	for _, file := range files {
		fileHash, err := computeFileHash(file)
		if err != nil {
			continue
		}

		cacheKey := computeCacheKey(fileHash, hookHash)
		cachePath := c.getCachePath(hookName, cacheKey)
		os.Remove(cachePath)
	}
	return nil
}

func (c *Cache) Clear() error {
	return os.RemoveAll(c.dir)
}

func (c *Cache) getCachePath(hookName, cacheKey string) string {
	return filepath.Join(c.dir, sanitizeName(hookName), cacheKey+".ok")
}

func computeFileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func computeCacheKey(fileHash, hookHash string) string {
	combined := fileHash + hookHash
	h := sha256.Sum256([]byte(combined))
	return hex.EncodeToString(h[:])
}

func ComputeHookHash(tool string, args []string, files string, glob string, exclude string) string {
	data := tool + "\x00" + strings.Join(args, "\x00") + "\x00" + files + "\x00" + glob + "\x00" + exclude
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])
}

// ComputeHookConfigHash computes a cache key covering all execution-affecting hook fields.
func ComputeHookConfigHash(hook config.Hook, fix bool) string {
	args := hook.Args
	if fix && len(hook.FixArgs) > 0 {
		args = hook.FixArgs
	}
	envKeys := make([]string, 0, len(hook.Env))
	for k := range hook.Env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)

	var b strings.Builder
	b.WriteString(hook.Tool)
	b.WriteByte(0)
	b.WriteString(hook.Run)
	b.WriteByte(0)
	b.WriteString(hook.Script)
	b.WriteByte(0)
	b.WriteString(hook.Runner)
	b.WriteByte(0)
	b.WriteString(hook.Root)
	b.WriteByte(0)
	b.WriteString(strings.Join(args, "\x00"))
	b.WriteByte(0)
	b.WriteString(hook.Files)
	b.WriteByte(0)
	b.WriteString(hook.Glob)
	b.WriteByte(0)
	b.WriteString(hook.Exclude)
	b.WriteByte(0)
	if fix {
		b.WriteString("fix=1")
	}
	for _, k := range envKeys {
		b.WriteByte(0)
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(hook.Env[k])
	}
	h := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(h[:])
}

func sanitizeName(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "/", "_"), "\\", "_")
}
