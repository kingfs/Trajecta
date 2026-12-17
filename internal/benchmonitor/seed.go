// Package benchmonitor builds the deterministic dataset behind
// `task bench:monitor` and the relative performance gate.
//
// The production deployment is roughly 1.8M traces and 18k sessions; the
// benchmark generates 1/100 of that (18k traces, 180 sessions, 100 steps each)
// so the shape of the data is right without the machine cost. Every row's
// content is derived from the seed, which is what lets two runs be compared.
//
// The timestamps are anchored to the run time rather than to a fixed date:
// the Monitor read endpoints are queried with relative windows (7d/30d), and a
// fixed anchor would silently age the dataset out of every window, turning the
// benchmark into a measurement of empty responses.
package benchmonitor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// Scale is the divisor applied to the production volume.
const Scale = 100

// Options describes one seed run.
type Options struct {
	OutputDir string
	Driver    string
	DSN       string
	Seed      int64
	Traces    int
	Sessions  int
	// StepsPerSession is informational for the volume calculation; traces are
	// assigned to sessions round-robin so the average matches it exactly.
	StepsPerSession int
	// Now anchors the newest trace; zero means the current UTC time. Tests can
	// pin it to keep a run reproducible at the cost of the 7d/30d windows.
	Now time.Time
}

// DefaultOptions returns the 1/100 production shape.
func DefaultOptions(outputDir string) Options {
	return Options{
		OutputDir:       outputDir,
		Driver:          "sqlite",
		Seed:            20261212,
		Traces:          18_000,
		Sessions:        180,
		StepsPerSession: 100,
	}
}

// Result reports what one seed run produced.
type Result struct {
	Traces    int    `json:"traces"`
	Sessions  int    `json:"sessions"`
	Cassettes int    `json:"cassettes"`
	Bytes     int64  `json:"bytes"`
	Scale     int    `json:"scale"`
	Hash      string `json:"content_hash"`
}

// Seed writes the dataset into the store under opts.OutputDir. It only touches
// that directory: the caller owns the temporary root and is expected to delete
// it.
func Seed(opts Options) (Result, error) {
	if opts.OutputDir == "" {
		return Result{}, fmt.Errorf("benchmonitor: output directory is required")
	}
	if opts.Driver == "" {
		opts.Driver = "sqlite"
	}
	if opts.Traces <= 0 || opts.Sessions <= 0 {
		return Result{}, fmt.Errorf("benchmonitor: traces and sessions must be positive")
	}

	dsn := opts.DSN
	if opts.Driver == "sqlite" {
		dsn = filepath.Join(opts.OutputDir, "trace_index.sqlite3")
	}
	st, err := store.NewWithDatabase(opts.OutputDir, opts.Driver, dsn, 4, 4)
	if err != nil {
		return Result{}, fmt.Errorf("benchmonitor: open store: %w", err)
	}
	defer func() { _ = st.Close() }()

	cassetteDir := filepath.Join(opts.OutputDir, "cassettes")
	if err := os.MkdirAll(cassetteDir, 0o755); err != nil {
		return Result{}, fmt.Errorf("benchmonitor: create cassette directory: %w", err)
	}

	random := rand.New(rand.NewSource(opts.Seed))
	hasher := fnv.New64a()
	anchor := opts.Now
	if anchor.IsZero() {
		anchor = time.Now().UTC()
	}
	// Truncate so the prelude timestamp has a stable textual length and the
	// seeded cassette sizes do not vary with sub-second precision.
	anchor = anchor.UTC().Truncate(time.Second)
	// The newest trace lands one minute before the anchor, so a 30d/7d window
	// always contains the whole/fraction of the dataset it was sized for.
	base := anchor.Add(-time.Duration(opts.Traces) * time.Minute)
	models := []string{"gpt-4o", "gpt-4o-mini", "claude-3-5-sonnet"}
	result := Result{Scale: Scale}

	for index := 0; index < opts.Traces; index++ {
		sessionIndex := index % opts.Sessions
		sessionID := fmt.Sprintf("bench-session-%03d", sessionIndex)
		model := models[index%len(models)]
		recorded := base.Add(time.Duration(index) * time.Minute)
		status := 200
		if index%50 == 0 {
			status = 429
		}
		promptTokens := 100 + random.Intn(900)
		completionTokens := 20 + random.Intn(180)

		path := filepath.Join(cassetteDir, fmt.Sprintf("bench-%05d.http", index))
		header, err := writeCassette(path, index, recorded, model, status, promptTokens, completionTokens)
		if err != nil {
			return Result{}, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return Result{}, fmt.Errorf("benchmonitor: stat cassette: %w", err)
		}
		result.Bytes += info.Size()
		result.Cassettes++

		// The store row must carry the real header the cassette wrote, not a
		// placeholder: the layout and ContentLength are part of the indexed
		// metadata the Monitor reads back.
		if _, err := st.UpsertLogWithGroupingAndTraceID(path, header, store.GroupingInfo{
			SessionID:     sessionID,
			SessionSource: "bench",
		}); err != nil {
			return Result{}, fmt.Errorf("benchmonitor: index trace %d: %w", index, err)
		}
		result.Traces++

		// Hash only what the seed controls. The store mints a random UUID per
		// trace, and neither that id nor the wall-clock anchor is part of the
		// benchmark's shape.
		fmt.Fprintf(hasher, "%d|%s|%s|%d|%d|%d\n",
			index, sessionID, model, status, promptTokens, completionTokens)
	}

	if err := st.RebuildSessionSummaries(); err != nil {
		return Result{}, fmt.Errorf("benchmonitor: rebuild session summaries: %w", err)
	}
	result.Sessions = opts.Sessions
	result.Hash = fmt.Sprintf("%016x", hasher.Sum64())
	return result, nil
}

func cassetteHeader(index int, recorded time.Time, model string, status, promptTokens, completionTokens int) recordfile.RecordHeader {
	return recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:  fmt.Sprintf("bench-req-%05d", index),
			Time:       recorded,
			Model:      model,
			Provider:   "openai",
			Operation:  "chat_completions",
			Endpoint:   "/v1/chat/completions",
			URL:        "http://bench.local/v1/chat/completions",
			Method:     "POST",
			StatusCode: status,
			DurationMs: int64(80 + index%400),
			TTFTMs:     int64(10 + index%90),
			ClientIP:   "127.0.0.1",
		},
		Usage: recordfile.UsageInfo{
			PromptTokens:     promptTokens,
			CompletionTokens: completionTokens,
			TotalTokens:      promptTokens + completionTokens,
		},
	}
}

func writeCassette(path string, index int, recorded time.Time, model string, status, promptTokens, completionTokens int) (recordfile.RecordHeader, error) {
	requestBody := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"bench question %d"}]}`, model, index)
	responseBody := fmt.Sprintf(`{"id":"bench-%05d","choices":[{"index":0,"message":{"role":"assistant","content":"bench answer %d"}}],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`,
		index, index, promptTokens, completionTokens, promptTokens+completionTokens)
	requestHeader := fmt.Sprintf("POST /v1/chat/completions HTTP/1.1\r\nHost: bench.local\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(requestBody))
	responseHeader := fmt.Sprintf("HTTP/1.1 %d OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", status, len(responseBody))
	payload := requestHeader + requestBody + "\n" + responseHeader + responseBody

	header := cassetteHeader(index, recorded, model, status, promptTokens, completionTokens)
	header.Meta.ContentLength = int64(len(responseBody))
	header.Layout = recordfile.LayoutInfo{
		ReqHeaderLen: int64(len(requestHeader)),
		ReqBodyLen:   int64(len(requestBody)),
		ResHeaderLen: int64(len(responseHeader)),
		ResBodyLen:   int64(len(responseBody)),
	}

	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		return recordfile.RecordHeader{}, fmt.Errorf("benchmonitor: marshal prelude: %w", err)
	}
	var buffer bytes.Buffer
	buffer.Write(prelude)
	buffer.WriteString(payload)
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		return recordfile.RecordHeader{}, fmt.Errorf("benchmonitor: write cassette: %w", err)
	}
	return header, nil
}

// JSON is a small helper for tests and tools that want the report on stdout.
func (r Result) JSON() json.RawMessage {
	encoded, _ := json.Marshal(r)
	return encoded
}
