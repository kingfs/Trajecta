package reanalysis

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// cassetteUsageRewrite holds the complete before and after content of a V3
// cassette whose prelude usage is being repaired. It is prepared and validated
// in memory before anything is written, and applied with a temp file plus
// rename so readers only ever see a complete cassette.
type cassetteUsageRewrite struct {
	path     string
	original []byte
	updated  []byte
	mode     fs.FileMode
	modTime  time.Time
}

// prepareCassetteUsageRewrite validates that the cassette can be rewritten and
// builds the complete new content without touching the filesystem. Rewriting is
// only defined for the V3 prelude format: a legacy V2 cassette has a fixed 2KB
// header block, so it is rejected here before the logs index is changed.
func prepareCassetteUsageRewrite(path string, parsed *recordfile.ParsedPrelude, after recordfile.UsageInfo) (*cassetteUsageRewrite, error) {
	if parsed == nil {
		return nil, fmt.Errorf("cassette prelude is missing")
	}
	if parsed.Header.Version != "LLM_PROXY_V3" {
		return nil, fmt.Errorf("cassette usage rewrite requires LLM_PROXY_V3, got %q", parsed.Header.Version)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if parsed.PayloadOffset < 0 || parsed.PayloadOffset > int64(len(content)) {
		return nil, fmt.Errorf("cassette payload offset %d is outside %d-byte recording", parsed.PayloadOffset, len(content))
	}
	header := parsed.Header
	header.Usage = after
	prelude, err := recordfile.MarshalPrelude(header, parsed.Events)
	if err != nil {
		return nil, err
	}
	payload := content[parsed.PayloadOffset:]
	updated := make([]byte, 0, len(prelude)+len(payload))
	updated = append(updated, prelude...)
	updated = append(updated, payload...)
	// Validate the rebuilt prelude before it can replace the source of truth.
	check, err := recordfile.ParsePrelude(updated)
	if err != nil {
		return nil, fmt.Errorf("rebuilt cassette prelude is invalid: %w", err)
	}
	if check.PayloadOffset != int64(len(prelude)) {
		return nil, fmt.Errorf("rebuilt cassette prelude ends at %d, want %d", check.PayloadOffset, len(prelude))
	}
	if !usageEqual(check.Header.Usage, after) {
		return nil, fmt.Errorf("rebuilt cassette usage = %+v, want %+v", check.Header.Usage, after)
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	return &cassetteUsageRewrite{
		path:     path,
		original: content,
		updated:  updated,
		mode:     mode,
		modTime:  info.ModTime(),
	}, nil
}

// apply atomically installs the repaired cassette.
func (r *cassetteUsageRewrite) apply() error {
	return writeCassetteFileAtomic(r.path, r.updated, r.mode, time.Time{})
}

// restore atomically puts the original cassette back after the index update
// failed. The original mode and modification time are preserved so the failed
// repair leaves the recording as it was.
func (r *cassetteUsageRewrite) restore() error {
	return writeCassetteFileAtomic(r.path, r.original, r.mode, r.modTime)
}

// writeCassetteFileAtomic writes the complete content to a temp file next to
// path, fsyncs, and renames it into place. A write failure or crash leaves
// either the previous complete cassette or the new complete cassette, never a
// truncated one. A non-zero modTime restores the original timestamp.
func writeCassetteFileAtomic(path string, data []byte, mode fs.FileMode, modTime time.Time) error {
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".usage-repair-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	discard := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if err := temp.Chmod(mode); err != nil {
		discard()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		discard()
		return err
	}
	if err := temp.Sync(); err != nil {
		discard()
		return err
	}
	if !modTime.IsZero() {
		if err := temp.Close(); err != nil {
			_ = os.Remove(tempPath)
			return err
		}
		if err := os.Chtimes(tempPath, modTime, modTime); err != nil {
			_ = os.Remove(tempPath)
			return err
		}
	} else if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	// The rename itself must survive a power loss, not only the file contents.
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}
