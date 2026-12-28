package detector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/detect"
	"github.com/kingfs/Trajecta/pkg/xir/hook"
)

// hotScanner is one third-party hot-lane scanner plus the XIR points it declares.
// An empty points slice means "not field-scoped": scan the whole body.
type hotScanner struct {
	scanner detect.Scanner
	points  []hook.Point
}

// Snapshot is an immutable compiled execution state built from a Config. The
// hot path and the read paths load it atomically; rebuilding happens only at
// startup and when an operator changes the plugin state (Republish), never per
// request.
type Snapshot struct {
	Config Config

	// stats is shared with the Runtime that published this snapshot. It is nil
	// for a validation-only build (ValidateConfig), which never serves traffic.
	stats *runtimeStats

	auditEngine *detect.Engine
	// auditByPoint indexes the audit scanners by the XIR point they declare, so
	// the audit lane runs a plugin only on the projection nodes whose point it
	// acts on. A plugin with no Points is registered under every point.
	auditByPoint map[hook.Point]*detect.Engine
	runner       *analyzer.Runner

	// secretmaskHot records whether the builtin credential/PII plugin runs on
	// the hot lane. Its findings are collected natively (keeping their RuleID so
	// rendering uses the exact compiled rule metadata) rather than through the
	// scanner adapter, which is the audit-lane path.
	secretmaskHot bool
	smSettings    secretmaskSettings
	smDisabled    map[string]bool

	// hotScanners are the enabled hot-lane scanner plugins other than the
	// builtin secretmask plugin (third-party detectors). Their maskable matches
	// become Vault candidates carrying rule metadata. A scanner that declares
	// hook Points is fed only those fields on the IR path; a scanner without
	// Points keeps whole-body coverage.
	hotScanners []hotScanner
}

// AuditEngine returns the compiled read-only engine for the audit detection
// lane. It is never nil for a built snapshot.
func (s *Snapshot) AuditEngine() *detect.Engine {
	if s == nil {
		return detect.New()
	}
	return s.auditEngine
}

// AuditEngineFor returns the audit engine scoped to one XIR point: only the
// plugins that declare point (or declare no point at all) run on it. A point
// with no matching plugin yields an empty engine. This is how a plugin scoped to
// message text never sees a sealed block — the audit lane simply does not run it
// there.
func (s *Snapshot) AuditEngineFor(point hook.Point) *detect.Engine {
	if s == nil {
		return detect.New()
	}
	if engine, ok := s.auditByPoint[point]; ok {
		return engine
	}
	return detect.New()
}

// Runner returns the compiled Observation-IR runner for the reanalysis lane.
func (s *Snapshot) Runner() *analyzer.Runner {
	if s == nil {
		return analyzer.NewRunnerList(analyzer.DefaultDetectors())
	}
	return s.runner
}

// buildSnapshot compiles a Config into an executable snapshot. A factory error
// aborts the build so a misconfigured plugin cannot silently drop out of a lane.
func buildSnapshot(cfg Config, stats *runtimeStats) (*Snapshot, error) {
	enabled := cfg.enabledSet()
	snap := &Snapshot{Config: cfg, stats: stats}

	engine := detect.New()
	auditByPoint := make(map[hook.Point]*detect.Engine, len(hook.AllPoints()))
	for _, point := range hook.AllPoints() {
		auditByPoint[point] = detect.New()
	}
	var detectors []analyzer.Detector
	for _, p := range Plugins() {
		if !enabled[p.ID] {
			continue
		}
		reg, ok := Lookup(p.ID)
		if !ok {
			continue
		}
		switch p.Contract {
		case ContractScanner:
			if p.HasLane(LaneAudit) {
				scanner, err := reg.NewScanner(cfg.SettingsFor(p.ID))
				if err != nil {
					return nil, fmt.Errorf("detector: build %q: %w", p.ID, err)
				}
				if err := engine.Register(scanner); err != nil {
					return nil, fmt.Errorf("detector: register %q: %w", p.ID, err)
				}
				// The same scanner instance serves every point it declares; an
				// unscoped plugin (no Points) serves all points.
				points := p.Points
				if len(points) == 0 {
					points = hook.AllPoints()
				}
				for _, point := range points {
					if err := auditByPoint[point].Register(scanner); err != nil {
						return nil, fmt.Errorf("detector: register %q at %s: %w", p.ID, point, err)
					}
				}
			}
			if p.HasLane(LaneHot) {
				if p.ID == PluginSecretmask {
					snap.secretmaskHot = true
					if raw := cfg.SettingsFor(p.ID); len(raw) > 0 {
						if err := json.Unmarshal(raw, &snap.smSettings); err != nil {
							return nil, fmt.Errorf("detector: secretmask settings: %w", err)
						}
					}
					switch strings.ToLower(strings.TrimSpace(snap.smSettings.HotScan)) {
					case "", "body":
						snap.smSettings.HotScan = "body"
					case "fields":
						snap.smSettings.HotScan = "fields"
					default:
						return nil, fmt.Errorf("detector: secretmask hot_scan %q is not body|fields", snap.smSettings.HotScan)
					}
					snap.smDisabled = make(map[string]bool, len(snap.smSettings.DisabledRules))
					for _, name := range snap.smSettings.DisabledRules {
						snap.smDisabled[name] = true
					}
					continue
				}
				scanner, err := reg.NewScanner(cfg.SettingsFor(p.ID))
				if err != nil {
					return nil, fmt.Errorf("detector: build %q: %w", p.ID, err)
				}
				snap.hotScanners = append(snap.hotScanners, hotScanner{scanner: scanner, points: p.Points})
			}
		case ContractObservation:
			det, err := reg.NewDetector(cfg.SettingsFor(p.ID))
			if err != nil {
				return nil, fmt.Errorf("detector: build %q: %w", p.ID, err)
			}
			detectors = append(detectors, det)
		}
	}
	snap.auditEngine = engine
	snap.auditByPoint = auditByPoint
	snap.runner = analyzer.NewRunnerList(detectors)
	return snap, nil
}

// Runtime owns the published snapshot and rebuilds it from the application
// database on demand. It is the detection analogue of the router's snapshot
// publication: configuration is read once per change, and the hot path only
// loads an immutable pointer.
type Runtime struct {
	st    *store.Store
	snap  atomic.Pointer[Snapshot]
	stats runtimeStats
}

// NewRuntime loads the plugin state and publishes the first snapshot.
func NewRuntime(ctx context.Context, st *store.Store) (*Runtime, error) {
	rt := &Runtime{st: st}
	if err := rt.Republish(ctx); err != nil {
		return nil, err
	}
	return rt, nil
}

// NewRuntimeFromConfig publishes cfg without reading the store. It is the
// startup fallback when the stored settings row cannot be compiled: the process
// keeps masking with the builtin defaults instead of disabling the runtime (a
// nil runtime would make the hot path fall back to a bare Vault and silently
// ignore disabled_rules / disable_pii).
func NewRuntimeFromConfig(cfg Config) (*Runtime, error) {
	rt := &Runtime{}
	snap, err := buildSnapshot(cfg, &rt.stats)
	if err != nil {
		return nil, err
	}
	rt.snap.Store(snap)
	return rt, nil
}

// ValidateConfig compiles cfg without publishing it, so a PATCH can reject a
// settings payload that would make the runtime unbuildable instead of
// persisting it and failing later.
func ValidateConfig(cfg Config) error {
	_, err := buildSnapshot(cfg, nil)
	return err
}

// ValidatePluginSettings compiles one plugin with settings without requiring
// the plugin to be currently enabled. ValidateConfig only compiles enabled
// plugins, so a PATCH to a disabled plugin's settings would otherwise skip
// validation and persist a payload that only fails when the operator later
// enables the plugin. It builds a one-plugin configuration through the same
// buildSnapshot path (including special-case settings validation such as
// secretmask's hot_scan), so the check cannot drift from the real build.
func ValidatePluginSettings(id string, settings Settings) error {
	if _, ok := Lookup(id); !ok {
		return fmt.Errorf("detector: unknown plugin %q", id)
	}
	return ValidateConfig(Config{
		Enabled:  []string{id},
		Settings: map[string]json.RawMessage{id: settings},
	})
}

// Snapshot returns the currently published snapshot.
func (r *Runtime) Snapshot() *Snapshot {
	if r == nil {
		return nil
	}
	return r.snap.Load()
}

// Republish reloads the plugin state and atomically replaces the snapshot. The
// monitor calls it after a successful enable/disable write so a change takes
// effect without a restart; a build failure leaves the previous snapshot live.
// CompileConfig builds the immutable snapshot for cfg without touching the
// live one. A caller that must persist and publish atomically compiles first,
// commits the row, then calls Install: the swap itself cannot fail, so the
// stored row and the running snapshot cannot diverge.
func (r *Runtime) CompileConfig(cfg Config) (*Snapshot, error) {
	if r == nil {
		return nil, errors.New("detector runtime is nil")
	}
	return buildSnapshot(cfg, &r.stats)
}

// Install atomically replaces the live snapshot with one built by CompileConfig.
func (r *Runtime) Install(snap *Snapshot) {
	if r == nil || snap == nil {
		return
	}
	r.snap.Store(snap)
}

func (r *Runtime) Republish(ctx context.Context) error {
	cfg, err := LoadConfig(ctx, r.st)
	if err != nil {
		return err
	}
	snap, err := buildSnapshot(cfg, &r.stats)
	if err != nil {
		return err
	}
	r.snap.Store(snap)
	return nil
}
