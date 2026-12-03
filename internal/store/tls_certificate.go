package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// tlsCertificateSettingKey is the app_settings row the imported certificate
// lives in. It is one value, not a table: the deployment serves one certificate
// and a history of replaced keys would only widen the secret's exposure.
const tlsCertificateSettingKey = "tls.certificate"

type tlsCertificateRecord struct {
	CertPEM    string    `json:"cert_pem"`
	KeySealed  string    `json:"key_sealed"`
	UploadedAt time.Time `json:"uploaded_at"`
}

// TLSCertificate is the certificate the operator imported for the Monitor.
type TLSCertificate struct {
	CertPEM    string
	KeyPEM     string
	UploadedAt time.Time
}

// SaveTLSCertificate persists a validated pair. The private key is sealed with
// the local secret, the same one that protects channel API keys; the public
// certificate is stored as PEM because it is not a secret.
func (s *Store) SaveTLSCertificate(ctx context.Context, certPEM, keyPEM string) (time.Time, error) {
	if s == nil || s.db == nil {
		return time.Time{}, errorsNewStoreClosed()
	}
	sealed, err := s.encryptSecretBytes([]byte(keyPEM))
	if err != nil {
		return time.Time{}, fmt.Errorf("seal certificate key: %w", err)
	}
	uploadedAt := time.Now().UTC()
	if err := s.SaveAppSettingJSON(ctx, tlsCertificateSettingKey, tlsCertificateRecord{
		CertPEM:    certPEM,
		KeySealed:  string(sealed),
		UploadedAt: uploadedAt,
	}); err != nil {
		return time.Time{}, err
	}
	return uploadedAt, nil
}

// LoadTLSCertificate returns the imported pair, unsealing the private key. A key
// that cannot be decrypted (the local secret was rotated by an old binary, or
// the row was written without one) is reported as an error rather than served.
func (s *Store) LoadTLSCertificate(ctx context.Context) (TLSCertificate, bool, error) {
	if s == nil || s.db == nil {
		return TLSCertificate{}, false, errorsNewStoreClosed()
	}
	var record tlsCertificateRecord
	ok, err := s.LoadAppSettingJSON(ctx, tlsCertificateSettingKey, &record)
	if err != nil || !ok {
		return TLSCertificate{}, false, err
	}
	key, err := s.decryptSecretBytes([]byte(record.KeySealed))
	if err != nil {
		return TLSCertificate{}, false, fmt.Errorf("unseal certificate key: %w", err)
	}
	return TLSCertificate{CertPEM: record.CertPEM, KeyPEM: string(key), UploadedAt: record.UploadedAt}, true, nil
}

// DeleteTLSCertificate removes the imported pair. The materialised files are the
// caller's to restore.
func (s *Store) DeleteTLSCertificate(ctx context.Context) (bool, error) {
	if s == nil || s.db == nil {
		return false, errorsNewStoreClosed()
	}
	return s.DeleteAppSetting(ctx, tlsCertificateSettingKey)
}

// resealedTLSCertificate returns the stored pair with its private key sealed by
// next, or nil when there is no imported certificate. It runs inside the key
// rotation transaction: a certificate left sealed with the retired key would be
// unreadable after the rotation and the Monitor would silently keep the old
// default.
func (s *Store) resealedTLSCertificate(ctx context.Context, tx *sql.Tx, previous, next *secretBox) (*tlsCertificateRecord, error) {
	var raw string
	if err := s.queryRowTx(tx, `SELECT value_json FROM app_settings WHERE setting_key = ?`, tlsCertificateSettingKey).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	var record tlsCertificateRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return nil, err
	}
	plain, err := previous.decryptSecretBytes([]byte(record.KeySealed))
	if err != nil {
		return nil, err
	}
	sealed, err := next.encryptSecretBytes(plain)
	if err != nil {
		return nil, err
	}
	record.KeySealed = string(sealed)
	return &record, nil
}
