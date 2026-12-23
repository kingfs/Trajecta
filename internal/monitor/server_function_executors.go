// server_function_executors.go holds the Responses function-executor state and configuration patching.

package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/opaudit"
	"github.com/kingfs/Trajecta/internal/responses/functionexec"
	"github.com/kingfs/Trajecta/internal/store"
)

func WithResponsesFunctionExecutorPersistence(st *store.Store) ResponsesFunctionExecutorStateOption {
	return func(s *ResponsesFunctionExecutorState) {
		s.store = st
	}
}

func WithResponsesFunctionExecutorManager(manager *functionexec.Manager) ResponsesFunctionExecutorStateOption {
	return func(s *ResponsesFunctionExecutorState) {
		s.manager = manager
	}
}

func NewResponsesFunctionExecutorState(cfg config.ResponsesFunctionExecutorConfig, opts ...ResponsesFunctionExecutorStateOption) *ResponsesFunctionExecutorState {
	state := &ResponsesFunctionExecutorState{cfg: cloneResponsesFunctionExecutorConfig(cfg)}
	for _, opt := range opts {
		if opt != nil {
			opt(state)
		}
	}
	return state
}

func (s *ResponsesFunctionExecutorState) summary() responsesFunctionExecutorsSummary {
	if s == nil {
		return responsesFunctionExecutorsSummaryFromConfig(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.RLock()
	cfg := cloneResponsesFunctionExecutorConfig(s.cfg)
	s.mu.RUnlock()
	return responsesFunctionExecutorsSummaryFromConfig(cfg)
}

func (s *ResponsesFunctionExecutorState) validate(req responsesFunctionExecutorUpdateRequest) (responsesFunctionExecutorsSummary, error) {
	if s == nil {
		s = NewResponsesFunctionExecutorState(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.RLock()
	cfg := cloneResponsesFunctionExecutorConfig(s.cfg)
	s.mu.RUnlock()
	updated, err := applyResponsesFunctionExecutorUpdate(cfg, req)
	if err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	return responsesFunctionExecutorsSummaryFromConfig(updated), nil
}

func (s *ResponsesFunctionExecutorState) apply(ctx context.Context, req responsesFunctionExecutorUpdateRequest) (responsesFunctionExecutorsSummary, error) {
	if s == nil {
		s = NewResponsesFunctionExecutorState(config.ResponsesFunctionExecutorConfig{})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	updated, err := applyResponsesFunctionExecutorUpdate(cloneResponsesFunctionExecutorConfig(s.cfg), req)
	if err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	if _, err := functionexec.Registrations(updated); err != nil {
		return responsesFunctionExecutorsSummary{}, err
	}
	if s.store != nil {
		// The snapshot and its success audit row commit together. Runtime
		// publication below happens only after the commit succeeds; the row is
		// marked handled only after that commit, so a failed transaction leaves
		// the request unhandled for the middleware's failure row.
		err := s.store.ConfigurationTransaction(ctx, func(tx *store.Store, commit func() error) error {
			if err := tx.SaveResponsesFunctionExecutorConfigSnapshot(ctx, updated); err != nil {
				return err
			}
			opaudit.SetChangeSummary(ctx, responsesFunctionExecutorAuditSummary(updated))
			if err := opaudit.RecordSuccessInTx(ctx, opaudit.NewRecorder(tx), tx); err != nil {
				return err
			}
			return commit()
		})
		if err != nil {
			return responsesFunctionExecutorsSummary{}, err
		}
		opaudit.MarkHandled(ctx)
	}
	if s.manager != nil {
		if err := s.manager.Apply(updated); err != nil {
			return responsesFunctionExecutorsSummary{}, err
		}
	}
	s.cfg = cloneResponsesFunctionExecutorConfig(updated)
	return responsesFunctionExecutorsSummaryFromConfig(updated), nil
}

func (r *responsesFunctionExecutorUpdateRequest) UnmarshalJSON(data []byte) error {
	type alias responsesFunctionExecutorUpdateRequest
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if err := validateJSONKeys(raw, map[string]struct{}{
		"validate_only":    {},
		"enabled":          {},
		"timeout":          {},
		"max_result_bytes": {},
		"redaction":        {},
		"executors":        {},
	}); err != nil {
		return err
	}
	if redactionRaw, ok := raw["redaction"]; ok {
		var redaction map[string]json.RawMessage
		if err := json.Unmarshal(redactionRaw, &redaction); err != nil {
			return err
		}
		if err := validateJSONKeys(redaction, map[string]struct{}{"arguments": {}, "output": {}}); err != nil {
			return err
		}
	}
	if executorsRaw, ok := raw["executors"]; ok {
		var executors []map[string]json.RawMessage
		if err := json.Unmarshal(executorsRaw, &executors); err != nil {
			return err
		}
		for _, executor := range executors {
			if err := validateJSONKeys(executor, map[string]struct{}{
				"name":    {},
				"type":    {},
				"enabled": {},
				"process": {},
			}); err != nil {
				return err
			}
			if processRaw, ok := executor["process"]; ok {
				var process map[string]json.RawMessage
				if err := json.Unmarshal(processRaw, &process); err != nil {
					return err
				}
				if err := validateJSONKeys(process, map[string]struct{}{
					"working_dir":              {},
					"require_absolute_command": {},
					"allowed_command_dirs":     {},
					"reject_root":              {},
				}); err != nil {
					return err
				}
			}
		}
	}
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*r = responsesFunctionExecutorUpdateRequest(decoded)
	_, r.ExecutorsSet = raw["executors"]
	return nil
}

func validateJSONKeys(raw map[string]json.RawMessage, allowed map[string]struct{}) error {
	for key := range raw {
		if _, ok := allowed[key]; !ok {
			return fmt.Errorf("unknown field %q", key)
		}
	}
	return nil
}

func applyResponsesFunctionExecutorUpdate(cfg config.ResponsesFunctionExecutorConfig, req responsesFunctionExecutorUpdateRequest) (config.ResponsesFunctionExecutorConfig, error) {
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if strings.TrimSpace(req.Timeout) != "" {
		timeout, err := time.ParseDuration(strings.TrimSpace(req.Timeout))
		if err != nil {
			return config.ResponsesFunctionExecutorConfig{}, errors.New("timeout must be a Go duration such as 5s")
		}
		cfg.Timeout = timeout
	}
	if req.MaxResultBytes != nil {
		cfg.MaxResultBytes = *req.MaxResultBytes
	}
	if req.Redaction != nil {
		if req.Redaction.Arguments != nil {
			cfg.Redaction.Arguments = *req.Redaction.Arguments
		}
		if req.Redaction.Output != nil {
			cfg.Redaction.Output = *req.Redaction.Output
		}
	}
	if req.ExecutorsSet {
		cfg.Executors = mergeResponsesFunctionExecutorBindings(cfg.Executors, req.Executors)
	}
	return cfg, nil
}

func mergeResponsesFunctionExecutorBindings(current []config.ResponsesFunctionExecutorBinding, patches []responsesFunctionExecutorBindingPatch) []config.ResponsesFunctionExecutorBinding {
	byName := make(map[string]config.ResponsesFunctionExecutorBinding, len(current))
	for _, binding := range current {
		byName[strings.TrimSpace(binding.Name)] = binding
	}
	out := make([]config.ResponsesFunctionExecutorBinding, 0, len(patches))
	for _, patch := range patches {
		name := strings.TrimSpace(patch.Name)
		binding := byName[name]
		binding.Name = name
		if strings.TrimSpace(patch.Type) != "" {
			binding.Type = patch.Type
		}
		if patch.Enabled != nil {
			binding.Enabled = cloneBoolPtr(patch.Enabled)
		}
		if patch.Process != nil {
			binding.Process.WorkingDir = patch.Process.WorkingDir
			if patch.Process.RequireAbsoluteCommand != nil {
				binding.Process.RequireAbsoluteCommand = *patch.Process.RequireAbsoluteCommand
			}
			if patch.Process.AllowedCommandDirs != nil {
				binding.Process.AllowedCommandDirs = append([]string{}, patch.Process.AllowedCommandDirs...)
			}
			if patch.Process.RejectRoot != nil {
				binding.Process.RejectRoot = *patch.Process.RejectRoot
			}
		}
		out = append(out, binding)
	}
	return out
}

func cloneResponsesFunctionExecutorConfig(cfg config.ResponsesFunctionExecutorConfig) config.ResponsesFunctionExecutorConfig {
	cfg.Warnings = append([]string{}, cfg.Warnings...)
	cfg.Executors = append([]config.ResponsesFunctionExecutorBinding(nil), cfg.Executors...)
	for i := range cfg.Executors {
		cfg.Executors[i].Enabled = cloneBoolPtr(cfg.Executors[i].Enabled)
		cfg.Executors[i].Args = append([]string{}, cfg.Executors[i].Args...)
		cfg.Executors[i].EnvAllowlist = append([]string{}, cfg.Executors[i].EnvAllowlist...)
		cfg.Executors[i].Process.AllowedCommandDirs = append([]string{}, cfg.Executors[i].Process.AllowedCommandDirs...)
		cfg.Executors[i].Warnings = append([]string{}, cfg.Executors[i].Warnings...)
		if cfg.Executors[i].Env != nil {
			env := make(map[string]string, len(cfg.Executors[i].Env))
			for key, value := range cfg.Executors[i].Env {
				env[key] = value
			}
			cfg.Executors[i].Env = env
		}
	}
	return cfg
}

func cloneBoolPtr(value *bool) *bool {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}
