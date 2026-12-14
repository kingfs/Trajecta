package benchmonitor

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SizeStats summarizes a byte-size distribution.
type SizeStats struct {
	Count int   `json:"count"`
	P50   int64 `json:"p50_bytes"`
	P95   int64 `json:"p95_bytes"`
	Max   int64 `json:"max_bytes"`
	Total int64 `json:"total_bytes"`
}

// StepStats summarizes how many steps a session carries.
type StepStats struct {
	Sessions int `json:"sessions"`
	P50      int `json:"p50"`
	P99      int `json:"p99"`
	Max      int `json:"max"`
}

// Distribution is the committed shape record behind the benchmark.
type Distribution struct {
	Scale           int       `json:"scale"`
	Cassette        SizeStats `json:"cassette"`
	StepsPerSession StepStats `json:"steps_per_session"`
}

// CollectCassetteSizes stats every .http file under dir. It never reads file
// contents, so it is safe to point at a real output_dir.
func CollectCassetteSizes(dir string) ([]int64, error) {
	var sizes []int64
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".http") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		sizes = append(sizes, info.Size())
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("benchmonitor: walk cassettes: %w", err)
	}
	sort.Slice(sizes, func(i, j int) bool { return sizes[i] < sizes[j] })
	return sizes, nil
}

// ComputeDistribution derives both distributions from raw observations.
func ComputeDistribution(sizes []int64, stepsPerSession []int) Distribution {
	steps := append([]int(nil), stepsPerSession...)
	sort.Ints(steps)

	distribution := Distribution{Scale: Scale}
	distribution.Cassette.Count = len(sizes)
	for _, size := range sizes {
		distribution.Cassette.Total += size
		if size > distribution.Cassette.Max {
			distribution.Cassette.Max = size
		}
	}
	distribution.Cassette.P50 = quantileInt64(sizes, 0.50)
	distribution.Cassette.P95 = quantileInt64(sizes, 0.95)

	distribution.StepsPerSession.Sessions = len(steps)
	distribution.StepsPerSession.P50 = quantileInt(steps, 0.50)
	distribution.StepsPerSession.P99 = quantileInt(steps, 0.99)
	if len(steps) > 0 {
		distribution.StepsPerSession.Max = steps[len(steps)-1]
	}
	return distribution
}

func quantileInt64(sorted []int64, fraction float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted)-1) * fraction)
	return sorted[index]
}

func quantileInt(sorted []int, fraction float64) int {
	if len(sorted) == 0 {
		return 0
	}
	index := int(float64(len(sorted)-1) * fraction)
	return sorted[index]
}

// WriteDistribution stores the distribution next to the baseline so a data
// shape change is visible in the same review as the performance numbers.
func WriteDistribution(path string, distribution Distribution) error {
	encoded, err := json.MarshalIndent(distribution, "", "  ")
	if err != nil {
		return fmt.Errorf("benchmonitor: encode distribution: %w", err)
	}
	if err := os.WriteFile(path, append(encoded, '\n'), 0o644); err != nil {
		return fmt.Errorf("benchmonitor: write distribution: %w", err)
	}
	return nil
}
