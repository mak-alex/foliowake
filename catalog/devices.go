package catalog

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

type DeviceProfile struct {
	ID        string `json:"id"`
	Nickname  string `json:"nickname"`
	CreatedAt int64  `json:"created_at"`
}

var ErrDeviceToken = errors.New("неверный или уже используемый ключ устройства")
var ErrDeviceRevoked = errors.New("доступ устройства отозван владельцем библиотеки")

// CreateDeviceInvite выдаёт одноразовое приглашение для новой установки.
func (s *Store) CreateDeviceInvite(ctx context.Context) (ProfileInvite, error) {
	now := time.Now()
	invite := ProfileInvite{Invite: profileToken(), ExpiresAt: now.Add(15 * time.Minute).Unix()}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM device_invites WHERE expires_at<=?`, now.Unix()); err != nil {
		return ProfileInvite{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO device_invites(token_sha,expires_at)
		SELECT ?,? WHERE (SELECT count(*) FROM device_invites)<32`, profileHash(invite.Invite), invite.ExpiresAt)
	if err != nil {
		return ProfileInvite{}, err
	}
	count, err := res.RowsAffected()
	if count == 0 && err == nil {
		err = errors.New("слишком много действующих приглашений устройств")
	}
	return invite, err
}

// RedeemDeviceInvite погашает приглашение и открывает сеанс одного устройства.
func (s *Store) RedeemDeviceInvite(ctx context.Context, invite, token string) (ProfileSession, error) {
	if !canonicalDeviceToken(invite) {
		return ProfileSession{}, ErrProfileInvite
	}
	if token == "" {
		token = profileToken()
	} else if !canonicalDeviceToken(token) || token == invite {
		return ProfileSession{}, ErrDeviceToken
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProfileSession{}, err
	}
	defer tx.Rollback()
	claim, err := tx.ExecContext(ctx, `DELETE FROM device_invites WHERE token_sha=? AND expires_at>?`, profileHash(invite), now)
	if err != nil {
		return ProfileSession{}, err
	}
	if n, err := claim.RowsAffected(); err != nil {
		return ProfileSession{}, err
	} else if n != 1 {
		return ProfileSession{}, ErrProfileInvite
	}
	session, err := insertDeviceSession(ctx, tx, token, now)
	if err != nil {
		return ProfileSession{}, err
	}
	return session, tx.Commit()
}

// ConnectDevice возвращает установленный профиль или атомарно создаёт его по новому ключу.
func (s *Store) ConnectDevice(ctx context.Context, token string) (ProfileSession, error) {
	if !canonicalDeviceToken(token) {
		return ProfileSession{}, ErrDeviceToken
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	session, err := s.connectedDevice(ctx, token)
	if !errors.Is(err, sql.ErrNoRows) {
		return session, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProfileSession{}, err
	}
	defer tx.Rollback()
	session, err = insertDeviceSession(ctx, tx, token, time.Now().Unix())
	if errors.Is(err, ErrDeviceToken) {
		// Параллельный слушатель мог первым завершить транзакцию для этого ключа.
		_ = tx.Rollback()
		return s.connectedDevice(ctx, token)
	}
	if err != nil {
		return ProfileSession{}, err
	}
	return session, tx.Commit()
}

func (s *Store) connectedDevice(ctx context.Context, token string) (ProfileSession, error) {
	var profile Profile
	var revoked sql.NullInt64
	var expires int64
	err := s.db.QueryRowContext(ctx, `SELECT p.id,p.nickname,d.revoked_at,s.expires_at FROM member_sessions s
		JOIN member_profiles p ON p.id=s.profile_id LEFT JOIN member_devices d ON d.profile_id=p.id
		WHERE s.token_sha=?`, profileHash(token)).Scan(&profile.ID, &profile.Nickname, &revoked, &expires)
	if err != nil {
		return ProfileSession{}, err
	}
	if !revoked.Valid || expires != 0 {
		return ProfileSession{}, ErrDeviceToken
	}
	if revoked.Int64 != 0 {
		return ProfileSession{}, ErrDeviceRevoked
	}
	profile.Device = true
	return ProfileSession{Token: token, Profile: profile}, nil
}

func insertDeviceSession(ctx context.Context, tx *sql.Tx, token string, now int64) (ProfileSession, error) {
	id := NewID()
	display := "Устройство " + strings.ToUpper(id[:8])
	internal := "device:" + id
	session := ProfileSession{Token: token, Profile: Profile{ID: id, Nickname: display, Device: true}}
	if _, err := tx.ExecContext(ctx, `INSERT INTO member_profiles(id,nickname,nickname_key,email,email_key,salt,password_hash)
		VALUES(?,?,?,'',?,X'',X'')`, id, display, internal, internal); err != nil {
		return ProfileSession{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO member_devices(profile_id,created_at) VALUES(?,?)`, id, now); err != nil {
		return ProfileSession{}, err
	}
	// Нулевой срок зарезервирован для сеанса устройства, действующего до отзыва.
	inserted, err := tx.ExecContext(ctx, `INSERT INTO member_sessions(token_sha,profile_id,expires_at)
		VALUES(?,?,0) ON CONFLICT(token_sha) DO NOTHING`, profileHash(token), id)
	if err != nil {
		return ProfileSession{}, err
	}
	if n, err := inserted.RowsAffected(); err != nil {
		return ProfileSession{}, err
	} else if n != 1 {
		return ProfileSession{}, ErrDeviceToken
	}
	return session, nil
}

func canonicalDeviceToken(token string) bool {
	if len(token) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(decoded) == 32
}

// DeviceProfiles возвращает только устройства с действующим сеансом.
func (s *Store) DeviceProfiles(ctx context.Context) ([]DeviceProfile, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.nickname,d.created_at FROM member_devices d
		JOIN member_profiles p ON p.id=d.profile_id WHERE d.revoked_at=0
		AND EXISTS(SELECT 1 FROM member_sessions WHERE profile_id=d.profile_id AND expires_at=0)
		ORDER BY d.created_at DESC,p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []DeviceProfile{}
	for rows.Next() {
		var d DeviceProfile
		if err := rows.Scan(&d.ID, &d.Nickname, &d.CreatedAt); err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	return devices, rows.Err()
}

// RevokeDeviceProfile отзывает доступ устройства, сохраняя его профиль и данные чтения.
func (s *Store) RevokeDeviceProfile(ctx context.Context, id string) error {
	if !ValidProfileID(id) {
		return sql.ErrNoRows
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// Хеш ключа сохраняется, чтобы отозванное устройство не могло зарегистрироваться повторно.
	res, err := s.db.ExecContext(ctx, `UPDATE member_devices SET revoked_at=CASE WHEN revoked_at=0 THEN ? ELSE revoked_at END
		WHERE profile_id=?`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
