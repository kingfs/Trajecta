package monitor

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/tlscert"
)

// maxTLSUploadBytes bounds the one authenticated body that can write a
// certificate. A PEM chain and key are a few kilobytes; the limit stops a
// mis-sized request before it allocates.
const maxTLSUploadBytes = 1 << 20

type tlsCertificateRequest struct {
	CertPEM string `json:"cert_pem"`
	KeyPEM  string `json:"key_pem"`
}

// tlsCertificateAPIHandler reports the certificate the Monitor serves and
// replaces it.
//
// GET is available to any signed-in operator because the page that shows the
// certificate is a status page; PUT checks the admin role itself, so the route
// can be registered with the ordinary auth gate and still refuse a non-admin.
func tlsCertificateAPIHandler(service *tlscert.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if service == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "certificate management is not configured"})
			return
		}
		switch r.Method {
		case http.MethodGet:
			status, err := service.Status(r.Context())
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, status)
		case http.MethodPut:
			// Replacing the certificate changes what every browser is served,
			// so it needs the admin role even though the status read does not.
			principal, ok := auth.PrincipalFromContext(r.Context())
			if !ok || !strings.EqualFold(strings.TrimSpace(principal.Role), "admin") {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin role required"})
				return
			}
			var request tlsCertificateRequest
			r.Body = http.MaxBytesReader(w, r.Body, maxTLSUploadBytes)
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid certificate payload"})
				return
			}
			if strings.TrimSpace(request.CertPEM) == "" || strings.TrimSpace(request.KeyPEM) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "both the certificate and its private key are required"})
				return
			}
			status, err := service.Import(r.Context(), []byte(request.CertPEM), []byte(request.KeyPEM))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			// Storing and writing the pair succeeded; a Caddy that could not be
			// reached yet is reported in the body, not turned into a failed
			// upload. The files are already correct for the next reload.
			writeJSON(w, http.StatusOK, status)
		default:
			http.NotFound(w, r)
		}
	}
}
