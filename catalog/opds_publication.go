package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
)

// OPDSPublication содержит отпечаток отдельного пароля и разрешённые корни источников.
type OPDSPublication struct {
	CatalogID    string            `json:"catalog_id"`
	PasswordHash [sha256.Size]byte `json:"password_hash"`
	Sources      map[string]string `json:"sources,omitempty"`
}

const (
	opdsPublicationKey    = "opds-publication-v1"
	lanOPDSPublicationKey = "lan-opds-publication-v1"
)

func (s *Store) OPDSPublication(ctx context.Context) (OPDSPublication, error) {
	return s.loadOPDSPublication(ctx, opdsPublicationKey)
}

// LANOPDSPublication хранится отдельно, чтобы HTTP никогда не принимал пароль HTTPS.
func (s *Store) LANOPDSPublication(ctx context.Context) (OPDSPublication, error) {
	return s.loadOPDSPublication(ctx, lanOPDSPublicationKey)
}

func (s *Store) loadOPDSPublication(ctx context.Context, key string) (OPDSPublication, error) {
	var grant OPDSPublication
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM catalog_meta WHERE key=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return grant, nil
	}
	if err != nil {
		return grant, err
	}
	err = json.Unmarshal([]byte(raw), &grant)
	return grant, err
}

func (s *Store) SaveOPDSPublication(ctx context.Context, grant OPDSPublication) error {
	return s.saveOPDSPublication(ctx, opdsPublicationKey, grant)
}

// SaveLANOPDSPublication не изменяет публикацию защищённого сервера.
func (s *Store) SaveLANOPDSPublication(ctx context.Context, grant OPDSPublication) error {
	return s.saveOPDSPublication(ctx, lanOPDSPublicationKey, grant)
}

func (s *Store) saveOPDSPublication(ctx context.Context, key string, grant OPDSPublication) error {
	grant.CatalogID = NewID()
	raw, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	// Идентификатор каталога сохраняется при смене пароля и отключении.
	_, err = s.db.ExecContext(ctx, `INSERT INTO catalog_meta(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=json_set(excluded.value,'$.catalog_id',
			COALESCE(json_extract(catalog_meta.value,'$.catalog_id'),json_extract(excluded.value,'$.catalog_id')))`,
		key, string(raw))
	return err
}
