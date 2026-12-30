package transfer

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/cassettepath"
	"github.com/kingfs/Trajecta/internal/store"
)

// ImportOptions controls one bundle import.
type ImportOptions struct {
	Bundle   string
	Password string

	// Apply writes the merge. Without it every check runs and a full report is
	// produced, but nothing in the database or on disk changes.
	Apply bool

	// ChannelMap forces source channel id -> target channel id. Both sides must
	// exist (source in the bundle, target in the database).
	ChannelMap map[string]string

	// ChannelStrategy is "reuse" (default: merge by base_url+api key) or
	// "create" (always create a new channel).
	ChannelStrategy string

	// KeepExistingFiles keeps a target cassette that differs from the bundle
	// instead of overwriting it, and reports the conflict.
	KeepExistingFiles bool

	Log *Logger
}

// Import merges one bundle into the target deployment. It is idempotent: an
// unchanged bundle imports to zero writes, and a newer bundle only updates
// what changed. Cassette files are written during the database transaction;
// if the transaction rolls back, the files this run created are removed so the
// index and the disk cannot disagree.
func Import(ctx context.Context, st *store.Store, outputDir string, opts ImportOptions) (*ImportResult, error) {
	start := time.Now()
	if st == nil {
		return nil, errors.New("import requires a store")
	}
	root, err := os.OpenRoot(outputDir)
	if errors.Is(err, os.ErrNotExist) && opts.Apply {
		if err := os.MkdirAll(outputDir, 0o700); err != nil {
			return nil, fmt.Errorf("create cassette output directory: %w", err)
		}
		root, err = os.OpenRoot(outputDir)
	}
	if err != nil && (opts.Apply || !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("open cassette output directory: %w", err)
	}
	if root != nil {
		defer root.Close()
	}
	log := opts.Log
	if log == nil {
		log = NewDiscardLogger()
	}
	strategy := strings.TrimSpace(opts.ChannelStrategy)
	if strategy == "" {
		strategy = "reuse"
	}
	if strategy != "reuse" && strategy != "create" {
		return nil, fmt.Errorf("unsupported --channel-strategy %q (want reuse|create)", strategy)
	}

	result := &ImportResult{Bundle: opts.Bundle, DryRun: !opts.Apply}

	cur, err := openBundle(opts.Bundle, opts.Password)
	if err != nil {
		return nil, err
	}
	defer cur.Close()

	manifest, err := cur.readManifest()
	if err != nil {
		return nil, err
	}
	log.Infof("bundle %s: format %s, created %s%s, window %s",
		opts.Bundle, manifest.Format, manifest.CreatedAt.Format(time.RFC3339),
		sourceLabel(manifest.SourceName), describeWindow(manifest.Window))
	if manifest.PasswordProtected && opts.Password == "" {
		return nil, errors.New("bundle is password-protected; pass --password or set TRAJECTA_IMPORT_PASSWORD")
	}
	if manifest.Compression != compressionGzip && manifest.Compression != compressionNone {
		return nil, fmt.Errorf("bundle compression %q is not supported", manifest.Compression)
	}
	if !opts.Apply {
		log.Noticef("dry run: nothing will be written; re-run with --apply to import")
	}

	createdFiles := []string{}
	filesPlaced := map[string]bool{}
	targetsLoaded := false
	var targets []targetChannel
	// The apply pass owns the backups; the dry-run pass never writes a file.
	var appliedState *importState

	run := func(view *store.Store, apply bool) error {
		s := newImportState(ctx, view, log, outputDir, apply, result, opts.ChannelMap)
		s.root = root
		if apply {
			appliedState = s
		}
		s.manifest = manifest
		s.resolver.strategyCreate = strategy == "create"
		s.keepExistingFiles = opts.KeepExistingFiles
		s.desiredFiles = map[string]desiredFile{}

		if !targetsLoaded {
			loaded, err := loadTargetChannels(ctx, view)
			if err != nil {
				return fmt.Errorf("load target channels: %w", err)
			}
			targets = loaded
			targetsLoaded = true
			log.Infof("target has %d channels", len(targets))
		}
		s.baseTargets = make(map[string]targetChannel, len(targets))
		for _, target := range targets {
			s.baseTargets[target.id] = target
			if target.hasExtras {
				s.resolver.markTargetMultiKey(target.id)
			}
		}

		seenTables := map[string]bool{}
		for {
			hdr, err := cur.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			switch {
			case strings.HasPrefix(hdr.Name, entryCassettesPrefix):
				rel, err := validateCassetteRelativePath(strings.TrimPrefix(hdr.Name, entryCassettesPrefix))
				if err != nil {
					return fmt.Errorf("invalid cassette entry %q: %w", hdr.Name, err)
				}
				if err := s.placeCassette(hdr, cur.body(), rel, &createdFiles, filesPlaced); err != nil {
					return err
				}
			case strings.HasPrefix(hdr.Name, entryChannelsPrefix) && strings.HasSuffix(hdr.Name, ".jsonl"):
				table := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, entryChannelsPrefix), ".jsonl")
				if seenTables[table] {
					return fmt.Errorf("bundle contains table %q twice", table)
				}
				seenTables[table] = true
				if err := dispatchTable(s, table, cur.body(), hdr.Size, targets); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unexpected bundle entry %q", hdr.Name)
			}
		}

		// The manifest is the integrity contract: every table it declares must
		// have arrived with exactly that many rows.
		for _, want := range manifest.Tables {
			got := int64(0)
			if rep, ok := s.byName[want.Name]; ok {
				got = rep.Processed
			}
			if got != want.Rows {
				return fmt.Errorf("bundle table %s has %d rows but the manifest declares %d (truncated bundle)", want.Name, got, want.Rows)
			}
		}
		s.flushTableReports()
		result.ChannelReuses = s.resolver.reused
		result.ChannelsCreated = append([]string(nil), s.resolver.created...)
		result.Cassettes = s.files
		return nil
	}

	if !opts.Apply {
		if err := run(st, false); err != nil {
			return nil, err
		}
		result.Duration = time.Since(start)
		return result, nil
	}

	err = st.ConfigurationTransaction(ctx, func(tx *store.Store, commit func() error) error {
		if err := run(tx, true); err != nil {
			return err
		}
		if len(result.ChannelReuses) > 0 || len(result.ChannelsCreated) > 0 {
			if err := tx.SaveAppSettingJSON(ctx, "channels.initialized", true); err != nil {
				return fmt.Errorf("mark channels configured: %w", err)
			}
		}
		return commit()
	})
	if err != nil {
		for _, rel := range createdFiles {
			if rmErr := root.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				log.Warnf("rollback could not remove %s: %v", rel, rmErr)
			}
		}
		if appliedState != nil {
			for targetPath, backupPath := range appliedState.backups {
				if rbErr := root.Rename(backupPath, targetPath); rbErr != nil {
					log.Warnf("rollback could not restore %s from %s: %v", targetPath, backupPath, rbErr)
				}
			}
		}
		return nil, err
	}
	if appliedState != nil {
		for _, backupPath := range appliedState.backups {
			if rmErr := root.Remove(backupPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				log.Warnf("could not remove import backup %s: %v", backupPath, rmErr)
			}
		}
	}

	// Session summaries are derived from logs; rebuilding them here is what
	// makes the imported sessions visible in the Monitor's history views.
	rebuildStart := time.Now()
	if err := st.RebuildSessionSummaries(); err != nil {
		result.warn("session summaries were not rebuilt (%v); run `trajecta db summary rebuild sessions`", err)
		log.Warnf("session summaries rebuild failed: %v", err)
	} else {
		result.SessionRebuilt = true
	}
	result.SessionRebuildDur = time.Since(rebuildStart)
	// Project attribution is derived from the cassettes, so the bundle cannot
	// carry it. Queue a bounded reparse instead of leaving the project page
	// empty until an operator remembers the backfill endpoint; the parse worker
	// drains the queue when `serve` starts.
	if queued, err := st.EnqueueProjectBackfill(time.Time{}, 5000); err != nil {
		result.warn("project attribution backfill was not queued (%v); run POST /api/projects/backfill", err)
		log.Warnf("project attribution backfill not queued: %v", err)
	} else if queued > 0 {
		result.ProjectBackfillQueued = queued
		log.Infof("queued %d parse jobs to rebuild project attribution after import", queued)
	}
	result.Duration = time.Since(start)
	log.Infof("import committed: %d tables, %d channels created, %d channels reused, %d cassettes copied, %d updated",
		len(result.Tables), len(result.ChannelsCreated), len(result.ChannelReuses),
		result.Cassettes.Copied, result.Cassettes.Updated)
	return result, nil
}

// desiredFile carries the mtime a cassette must have so the next index Sync
// does not consider it new, and whether the file must not be written because
// its index row was skipped as a conflict.
type desiredFile struct {
	modTimeNs int64
	skip      bool
}

func sourceLabel(name string) string {
	if name == "" {
		return ""
	}
	return " from " + name
}

func describeWindow(w Window) string {
	if w.All {
		return "all recorded data"
	}
	parts := []string{}
	if w.Since != nil {
		parts = append(parts, "since "+w.Since.Format(time.RFC3339))
	}
	if w.Until != nil {
		parts = append(parts, "until "+w.Until.Format(time.RFC3339))
	}
	return strings.Join(parts, " ")
}

// dispatchTable routes one db/<table>.jsonl entry to its handler.
func dispatchTable(s *importState, table string, body io.Reader, size int64, targets []targetChannel) error {
	switch table {
	case "channel_configs":
		return s.handleChannelConfigs(body, size, targets)
	case "channel_credentials":
		return s.handleChannelCredentials(body, size)
	case "channel_models":
		return s.handleChannelModels(body, size)
	case "model_aliases":
		return s.handleModelAliases(body, size)
	case "project_aliases":
		return s.handleProjectAliases(body, size)
	case "model_catalog":
		return s.handleModelCatalog(body, size)
	case "app_settings":
		return s.handleAppSettings(body, size)
	case "channel_probe_runs":
		return s.handleChannelProbeRuns(body, size)
	case "datasets", "eval_runs", "experiment_runs", "dataset_examples", "scores":
		// Retired eval tables: an old bundle still carries them. Read the
		// entry to the end, report it as legacy-skipped and keep going.
		return s.skipLegacyEvalTable(table, body, size)
	case "responses":
		return s.handleResponses(body, size)
	case "response_items":
		return s.handleResponseItems(body, size)
	case "request_audits":
		return s.handleRequestAudits(body, size)
	case "execution_events":
		return s.handleExecutionEvents(body, size)
	case "tool_call_audits":
		return s.handleToolCallAudits(body, size)
	case "system_events":
		return s.handleSystemEvents(body, size)
	case "analysis_runs":
		return s.handleAnalysisRuns(body, size)
	case "logs":
		return s.handleLogs(body, size)
	case "upstream_exchanges":
		return s.handleUpstreamExchanges(body, size)
	case "credential_mask_audits":
		return s.handleCredentialMaskAudits(body, size)
	case "credential_mask_event_states":
		return s.handleCredentialMaskEventStates(body, size)
	case "operation_audit_logs":
		return s.handleOperationAuditLogs(body, size)
	case "semantic_nodes":
		// Dropped by migration 20261111000000; an older bundle still carries it.
		// Read it to the end, report it as legacy-skipped and keep going:
		// failing the whole import would make an old backup unrestorable.
		return s.skipDroppedTable(table, body, size)
	default:
		return fmt.Errorf("bundle contains unknown table %q", table)
	}
}

// placeCassette writes one cassette file. An identical existing file is left
// alone, a differing one is replaced (unless --keep-existing-files), and a
// path whose index row was skipped is never touched.
func (s *importState) placeCassette(hdr *tar.Header, body io.Reader, rel string, created *[]string, placed map[string]bool) error {
	if placed[rel] {
		return nil
	}
	placed[rel] = true
	desired, wanted := s.desiredFiles[rel]
	if !wanted && !s.manifest.Window.All {
		// Nothing indexes this file, so a windowed import does not scatter it
		// into the target vault.
		return nil
	}
	if desired.skip {
		return nil
	}
	s.files.Processed++

	var fi os.FileInfo
	statErr := error(os.ErrNotExist)
	if s.root != nil {
		fi, statErr = s.root.Stat(rel)
	}
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("inspect cassette %q: %w", rel, statErr)
	}
	exists := statErr == nil
	if exists && !fi.Mode().IsRegular() {
		return fmt.Errorf("cassette %q is not a regular file", rel)
	}
	identical := false
	if exists {
		identical = fi.Size() == hdr.Size
		if identical && desired.modTimeNs > 0 {
			identical = fi.ModTime().UnixNano() == desired.modTimeNs
		}
	}
	switch {
	case exists && identical:
		s.files.SkippedIdentical++
		s.log.Infof("cassette %s already present and identical; skipped", rel)
		return nil
	case exists && s.keepExistingFiles:
		s.files.Conflicts++
		if len(s.files.ConflictSamples) < 20 {
			s.files.ConflictSamples = append(s.files.ConflictSamples, rel)
		}
		s.log.Warnf("cassette %s differs from the existing file; kept existing (--keep-existing-files)", rel)
		return nil
	case !s.apply:
		if exists {
			s.files.Updated++
			s.log.Infof("cassette %s would be updated (existing file differs)", rel)
		} else {
			s.files.Copied++
			s.log.Infof("cassette %s would be copied", rel)
		}
		return nil
	}
	if err := s.writeCassetteFile(hdr, body, rel, desired, created, exists); err != nil {
		return err
	}
	if exists {
		s.files.Updated++
		s.log.Infof("cassette %s updated (existing file differed)", rel)
	} else {
		s.files.Copied++
		s.log.Infof("cassette %s copied", rel)
	}
	return nil
}

func (s *importState) writeCassetteFile(hdr *tar.Header, body io.Reader, rel string, desired desiredFile, created *[]string, existed bool) error {
	if err := s.root.MkdirAll(filepath.Dir(rel), 0o700); err != nil {
		return fmt.Errorf("create cassette directory: %w", err)
	}
	tmp := rel + ".importing-" + rand.Text()
	f, err := s.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	defer s.root.Remove(tmp)
	if _, err := io.Copy(f, body); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The index compares mtime and size to decide whether a file is new; giving
	// the copy the recorded mtime keeps the next Sync from re-indexing the whole
	// imported set.
	mt := hdr.ModTime
	if desired.modTimeNs > 0 {
		mt = time.Unix(0, desired.modTimeNs)
	}
	if err := s.root.Chtimes(tmp, mt, mt); err != nil {
		return err
	}
	if existed {
		// Move the target's own bytes aside first. A bare rename over the file
		// loses them for good if the transaction later rolls back, leaving the
		// vault holding the bundle's cassette while the index still describes the
		// target's row.
		backup := rel + ".import-backup-" + rand.Text()
		if err := s.root.Rename(rel, backup); err != nil {
			return fmt.Errorf("preserve existing cassette: %w", err)
		}
		s.backups[rel] = backup
	}
	if err := s.root.Rename(tmp, rel); err != nil {
		return err
	}
	if !existed {
		*created = append(*created, rel)
	}
	return nil
}

func validateCassetteRelativePath(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	if rel == "." || !fs.ValidPath(rel) || strings.ContainsRune(rel, '\x00') || hasWindowsDrivePrefix(rel) {
		return "", errors.New("path must be a clean relative path without a volume prefix")
	}
	rel, _ = cassettepath.SanitizeRelativePath(rel)
	if !strings.HasSuffix(rel, ".http") {
		return "", errors.New("cassette path must end in .http")
	}
	return rel, nil
}

// hasWindowsDrivePrefix reports whether the first component looks like a
// Windows drive. Other colons (notably the "host:port" site segment an older
// deployment recorded) are safe to replace with underscores, but a drive
// prefix keeps its special meaning to the OS and is still rejected.
func hasWindowsDrivePrefix(rel string) bool {
	if len(rel) < 2 || rel[1] != ':' {
		return false
	}
	first := rel[0]
	return (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z')
}
