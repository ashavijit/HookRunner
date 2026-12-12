package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type HookSample struct {
	DurationMs int64     `json:"duration_ms"`
	Success    bool      `json:"success"`
	Timestamp  time.Time `json:"timestamp"`
}

type Store struct {
	Hooks map[string][]HookSample `json:"hooks"`
}

type Summary struct {
	Name   string
	Runs   int
	AvgMs  int64
	MaxMs  int64
	LastMs int64
}

const maxSamplesPerHook = 50

func metricsPath(workDir string) string {
	return filepath.Join(workDir, ".hookrunner", "metrics.json")
}

func Load(workDir string) (*Store, error) {
	data, err := os.ReadFile(metricsPath(workDir))
	if os.IsNotExist(err) {
		return &Store{Hooks: make(map[string][]HookSample)}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(data, &s); err != nil {
		return &Store{Hooks: make(map[string][]HookSample)}, nil
	}
	if s.Hooks == nil {
		s.Hooks = make(map[string][]HookSample)
	}
	return &s, nil
}

func Record(workDir string, samples map[string]HookSample) error {
	if len(samples) == 0 {
		return nil
	}
	s, err := Load(workDir)
	if err != nil {
		return err
	}
	for name, sample := range samples {
		list := append(s.Hooks[name], sample)
		if len(list) > maxSamplesPerHook {
			list = list[len(list)-maxSamplesPerHook:]
		}
		s.Hooks[name] = list
	}
	p := metricsPath(workDir)
	if mkErr := os.MkdirAll(filepath.Dir(p), 0755); mkErr != nil {
		return mkErr
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0600)
}

func Summarize(s *Store) []Summary {
	if s == nil || len(s.Hooks) == 0 {
		return nil
	}
	names := make([]string, 0, len(s.Hooks))
	for name := range s.Hooks {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]Summary, 0, len(names))
	for _, name := range names {
		list := s.Hooks[name]
		if len(list) == 0 {
			continue
		}
		var sum, maxMs int64
		for _, item := range list {
			sum += item.DurationMs
			if item.DurationMs > maxMs {
				maxMs = item.DurationMs
			}
		}
		out = append(out, Summary{
			Name:   name,
			Runs:   len(list),
			AvgMs:  sum / int64(len(list)),
			MaxMs:  maxMs,
			LastMs: list[len(list)-1].DurationMs,
		})
	}
	return out
}
