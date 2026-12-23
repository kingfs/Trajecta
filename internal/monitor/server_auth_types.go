// server_auth_types.go holds the auth request/response view types and token projections.

package monitor

import (
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type meResponse struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Scope    string `json:"scope"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type createTokenRequest struct {
	Name          string   `json:"name"`
	Scope         string   `json:"scope"`
	TTL           string   `json:"ttl"`
	AllowedModels []string `json:"allowed_models"`
	RPMLimit      int      `json:"rpm_limit"`
}

type createTokenResponse struct {
	Token         string   `json:"token"`
	Prefix        string   `json:"prefix"`
	AllowedModels []string `json:"allowed_models"`
	RPMLimit      int      `json:"rpm_limit"`
}

type tokenListResponse struct {
	Items []tokenItem `json:"items"`
	Total int         `json:"total"`
}

type tokenItem struct {
	ID            int        `json:"id"`
	Name          string     `json:"name"`
	Prefix        string     `json:"prefix"`
	Scope         string     `json:"scope"`
	AllowedModels []string   `json:"allowed_models"`
	RPMLimit      int        `json:"rpm_limit"`
	Enabled       bool       `json:"enabled"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
}

func tokenItemFromRecord(record auth.TokenRecord) tokenItem {
	allowedModels := record.AllowedModels
	if allowedModels == nil {
		allowedModels = []string{}
	}
	return tokenItem{
		ID:            record.ID,
		Name:          record.Name,
		Prefix:        record.Prefix,
		Scope:         record.Scope,
		AllowedModels: allowedModels,
		RPMLimit:      record.RPMLimit,
		Enabled:       record.Enabled,
		Status:        tokenStatus(record),
		CreatedAt:     record.CreatedAt,
		ExpiresAt:     record.ExpiresAt,
		LastUsedAt:    record.LastUsedAt,
	}
}

func tokenStatus(record auth.TokenRecord) string {
	if !record.Enabled {
		return "revoked"
	}
	if record.ExpiresAt != nil && time.Now().UTC().After(*record.ExpiresAt) {
		return "expired"
	}
	return "active"
}
