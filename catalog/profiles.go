package catalog

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"libreshelf/config"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const profileSchema = `
CREATE TABLE IF NOT EXISTS member_profiles(
 id TEXT PRIMARY KEY,nickname TEXT NOT NULL,nickname_key TEXT NOT NULL UNIQUE,
 email TEXT NOT NULL,email_key TEXT NOT NULL UNIQUE,salt BLOB NOT NULL,password_hash BLOB NOT NULL,
 totp TEXT NOT NULL DEFAULT '',pending_totp TEXT NOT NULL DEFAULT '',pending_until INTEGER NOT NULL DEFAULT 0,
 last_totp_step INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS member_preferences(
 profile_id TEXT PRIMARY KEY REFERENCES member_profiles(id) ON DELETE CASCADE,prefs TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS member_sessions(
 token_sha BLOB PRIMARY KEY,profile_id TEXT NOT NULL REFERENCES member_profiles(id) ON DELETE CASCADE,expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS member_sessions_profile ON member_sessions(profile_id,expires_at DESC);
CREATE TABLE IF NOT EXISTS member_invites(
 token_sha BLOB PRIMARY KEY,expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS device_invites(
 token_sha BLOB PRIMARY KEY,expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS member_devices(
 profile_id TEXT PRIMARY KEY REFERENCES member_profiles(id) ON DELETE CASCADE,
 created_at INTEGER NOT NULL,revoked_at INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
`

type profileContextKey struct{}

// WithProfile переносит уже проверенную сервером идентичность в операции каталога.
func WithProfile(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, profileContextKey{}, id)
}

// ProfileID возвращает пустую область для существующего локального владельца.
func ProfileID(ctx context.Context) string {
	id, _ := ctx.Value(profileContextKey{}).(string)
	return id
}

// ValidProfileID проверяет идентификатор перед обращением к каталогу профиля на диске.
func ValidProfileID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && err == nil && strings.ToLower(id) == id
}

type Profile struct {
	ID        string `json:"id"`
	Nickname  string `json:"nickname"`
	Email     string `json:"email"`
	TwoFactor bool   `json:"two_factor"`
	Device    bool   `json:"device,omitempty"`
}

type ProfileSession struct {
	Token   string  `json:"token"`
	Profile Profile `json:"profile"`
}

type ProfileInvite struct {
	Invite    string `json:"invite"`
	ExpiresAt int64  `json:"expires_at"`
}

type TOTPSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

var (
	ErrProfileCredentials          = errors.New("проверьте никнейм, почту, пароль и код")
	ErrProfileCodeRequired         = errors.New("введите код из приложения-аутентификатора")
	ErrProfileInvite               = errors.New("приглашение неверно, истекло или уже использовано")
	ErrProfileIdentity             = errors.New("никнейм или почта уже используются")
	ErrProfileRegistrationNickname = errors.New("для новой учётной записи укажите никнейм из 2–32 букв, цифр или знаков ._-, кроме имени владельца")
	ErrProfileRegistrationEmail    = errors.New("укажите корректный адрес электронной почты")
	ErrProfileRegistrationPassword = errors.New("введите непустой пароль объёмом до 512 байт без управляющих символов")
)

var nicknamePattern = regexp.MustCompile(`^[\pL\pN][\pL\pN_.-]{1,31}$`)

func profileToken() string { return base64.RawURLEncoding.EncodeToString(randBytes(32)) }

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func profileHash(token string) []byte {
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func profilePassword(password string, salt []byte) []byte {
	hash, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		panic(err)
	}
	return hash
}

func verifyProfilePassword(password string, salt, hash []byte) bool {
	if len(password) > 512 || len(password) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(profilePassword(password, salt), hash) == 1
}

// CreateInvite выдаёт одноразовое приглашение с ограниченным сроком действия.
func (s *Store) CreateInvite(ctx context.Context) (ProfileInvite, error) {
	now := time.Now()
	invite := ProfileInvite{Invite: profileToken(), ExpiresAt: now.Add(24 * time.Hour).Unix()}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM member_invites WHERE expires_at<=?`, now.Unix()); err != nil {
		return ProfileInvite{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO member_invites(token_sha,expires_at)
		SELECT ?,? WHERE (SELECT count(*) FROM member_invites)<32`, profileHash(invite.Invite), invite.ExpiresAt)
	if err != nil {
		return ProfileInvite{}, err
	}
	n, err := res.RowsAffected()
	if n == 0 && err == nil {
		err = errors.New("слишком много действующих приглашений")
	}
	return invite, err
}

// RegisterProfile использует приглашение и создаёт начальный сеанс в одной транзакции.
func (s *Store) RegisterProfile(ctx context.Context, invite, nickname, email, password string) (ProfileSession, error) {
	if len(invite) != 43 {
		return ProfileSession{}, ErrProfileInvite
	}
	nickname, email = strings.TrimSpace(nickname), strings.TrimSpace(email)
	if !nicknamePattern.MatchString(nickname) {
		return ProfileSession{}, errors.New("никнейм должен содержать от 2 до 32 букв, цифр или знаков ._-")
	}
	address, err := mail.ParseAddress(email)
	if len(email) > 254 || err != nil || address.Name != "" || address.Address != email {
		return ProfileSession{}, errors.New("укажите адрес электронной почты")
	}
	return s.insertProfile(ctx, invite, nickname, email, password)
}

func (s *Store) insertProfile(ctx context.Context, invite, nickname, email, password string) (ProfileSession, error) {
	if len(password) > 512 || strings.TrimSpace(password) == "" || !utf8.ValidString(password) || strings.ContainsFunc(password, unicode.IsControl) {
		return ProfileSession{}, ErrProfileRegistrationPassword
	}
	salt := randBytes(16)
	hash := profilePassword(password, salt)
	now := time.Now()
	session := ProfileSession{Token: profileToken(), Profile: Profile{ID: NewID(), Nickname: nickname, Email: email}}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProfileSession{}, err
	}
	defer tx.Rollback()
	if invite != "" {
		claim, err := tx.ExecContext(ctx, `DELETE FROM member_invites WHERE token_sha=? AND expires_at>?`, profileHash(invite), now.Unix())
		if err != nil {
			return ProfileSession{}, err
		}
		if n, err := claim.RowsAffected(); err != nil {
			return ProfileSession{}, err
		} else if n != 1 {
			return ProfileSession{}, ErrProfileInvite
		}
	}
	nicknameKey, emailKey := strings.ToLower(nickname), strings.ToLower(email)
	if emailKey == "" {
		// Отдельное пространство ключей сохраняет уникальность профилей без почты.
		emailKey = "nickname:" + nicknameKey
	}
	insert, err := tx.ExecContext(ctx, `INSERT INTO member_profiles(id,nickname,nickname_key,email,email_key,salt,password_hash)
		VALUES(?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, session.Profile.ID, nickname, nicknameKey, email, emailKey, salt, hash)
	if err != nil {
		return ProfileSession{}, err
	}
	if n, err := insert.RowsAffected(); err != nil {
		return ProfileSession{}, err
	} else if n != 1 {
		return ProfileSession{}, ErrProfileIdentity
	}
	if err := insertProfileSession(ctx, tx, session, now); err != nil {
		return ProfileSession{}, err
	}
	return session, tx.Commit()
}

func insertProfileSession(ctx context.Context, tx *sql.Tx, session ProfileSession, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM member_sessions WHERE (expires_at>0 AND expires_at<=?)
		OR (profile_id=? AND token_sha NOT IN (SELECT token_sha FROM member_sessions WHERE profile_id=? ORDER BY expires_at DESC LIMIT 15))`,
		now.Unix(), session.Profile.ID, session.Profile.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO member_sessions(token_sha,profile_id,expires_at) VALUES(?,?,?)`,
		profileHash(session.Token), session.Profile.ID, now.AddDate(0, 6, 0).Unix())
	return err
}

// LoginProfile проверяет пароль и, при необходимости, одноразовый код без повторного использования.
func (s *Store) LoginProfile(ctx context.Context, login, password, code string) (ProfileSession, error) {
	return s.loginProfile(ctx, login, password, code, false)
}

// LoginOrRegisterProfile создаёт новый профиль для неизвестного имени только при первом входе.
func (s *Store) LoginOrRegisterProfile(ctx context.Context, login, password, code string) (ProfileSession, error) {
	return s.loginProfile(ctx, login, password, code, true)
}

func (s *Store) loginProfile(ctx context.Context, login, password, code string, allowRegistration bool) (ProfileSession, error) {
	login = strings.TrimSpace(login)
	if len(login) > 254 || len(login) == 0 {
		return ProfileSession{}, ErrProfileCredentials
	}
	var session ProfileSession
	var salt, hash []byte
	var secret string
	key := strings.ToLower(login)
	err := s.db.QueryRowContext(ctx, `SELECT id,nickname,email,salt,password_hash,totp FROM member_profiles
		WHERE (nickname_key=? OR (email_key=? AND email<>'')) AND NOT EXISTS(SELECT 1 FROM member_devices WHERE profile_id=member_profiles.id)`,
		key, key).Scan(&session.Profile.ID, &session.Profile.Nickname, &session.Profile.Email, &salt, &hash, &secret)
	if errors.Is(err, sql.ErrNoRows) {
		if allowRegistration && strings.TrimSpace(code) == "" {
			var email string
			if strings.Contains(login, "@") {
				address, err := mail.ParseAddress(login)
				if err != nil || address.Name != "" || address.Address != login {
					return ProfileSession{}, ErrProfileRegistrationEmail
				}
				email = login
			} else if !nicknamePattern.MatchString(login) || key == "owner" || key == "владелец" {
				return ProfileSession{}, ErrProfileRegistrationNickname
			}
			created, err := s.insertProfile(ctx, "", login, email, password)
			if errors.Is(err, ErrProfileIdentity) {
				return s.LoginProfile(ctx, login, password, code)
			}
			return created, err
		}
		_ = verifyProfilePassword(password, make([]byte, 16), make([]byte, 32))
		return ProfileSession{}, ErrProfileCredentials
	}
	if err != nil {
		return ProfileSession{}, err
	}
	if !verifyProfilePassword(password, salt, hash) {
		return ProfileSession{}, ErrProfileCredentials
	}
	now := time.Now()
	var step int64
	if secret != "" {
		if strings.TrimSpace(code) == "" {
			return ProfileSession{}, ErrProfileCodeRequired
		}
		step = checkTOTP(secret, code, now)
		if step == 0 {
			return ProfileSession{}, ErrProfileCredentials
		}
	}
	session.Token = profileToken()
	session.Profile.TwoFactor = secret != ""
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ProfileSession{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE member_profiles SET last_totp_step=? WHERE id=? AND totp=?
		AND (totp='' OR last_totp_step<?)`, step, session.Profile.ID, secret, step)
	if err != nil {
		return ProfileSession{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return ProfileSession{}, err
	} else if n != 1 {
		return ProfileSession{}, ErrProfileCredentials
	}
	if err := insertProfileSession(ctx, tx, session, now); err != nil {
		return ProfileSession{}, err
	}
	return session, tx.Commit()
}

// SessionProfile ищет действующий сеанс по хешу предъявленного токена.
func (s *Store) SessionProfile(ctx context.Context, token string) (Profile, error) {
	var p Profile
	if len(token) != 43 {
		return p, sql.ErrNoRows
	}
	err := s.db.QueryRowContext(ctx, `SELECT p.id,p.nickname,p.email,p.totp<>'',d.profile_id IS NOT NULL FROM member_sessions s
		JOIN member_profiles p ON p.id=s.profile_id LEFT JOIN member_devices d ON d.profile_id=p.id
		WHERE s.token_sha=? AND ((d.profile_id IS NULL AND s.expires_at>?) OR (d.revoked_at=0 AND s.expires_at=0))`,
		profileHash(token), time.Now().Unix()).Scan(&p.ID, &p.Nickname, &p.Email, &p.TwoFactor, &p.Device)
	return p, err
}

// CloseProfileSession отзывает только предъявленный сеанс.
func (s *Store) CloseProfileSession(ctx context.Context, token string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	id, hash := ProfileID(ctx), profileHash(token)
	res, err := s.db.ExecContext(ctx, `UPDATE member_devices SET revoked_at=CASE WHEN revoked_at=0 THEN ? ELSE revoked_at END
		WHERE profile_id=? AND EXISTS(SELECT 1 FROM member_sessions WHERE token_sha=? AND profile_id=?)`, time.Now().Unix(), id, hash, id)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil || count > 0 {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM member_sessions WHERE token_sha=? AND profile_id=?`, hash, id)
	return err
}

// BeginProfileTOTP создаёт секрет сроком на десять минут и оставляет прежний вход действующим до подтверждения.
func (s *Store) BeginProfileTOTP(ctx context.Context, password string) (TOTPSetup, error) {
	var nickname, existing string
	var salt, hash []byte
	id := ProfileID(ctx)
	if err := s.db.QueryRowContext(ctx, `SELECT nickname,totp,salt,password_hash FROM member_profiles WHERE id=?
		AND NOT EXISTS(SELECT 1 FROM member_devices WHERE profile_id=member_profiles.id)`, id).
		Scan(&nickname, &existing, &salt, &hash); err != nil {
		return TOTPSetup{}, err
	}
	if !verifyProfilePassword(password, salt, hash) || existing != "" {
		return TOTPSetup{}, ErrProfileCredentials
	}
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randBytes(20))
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE member_profiles SET pending_totp=?,pending_until=? WHERE id=? AND totp=''`,
		secret, time.Now().Add(10*time.Minute).Unix(), id)
	if err != nil {
		return TOTPSetup{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return TOTPSetup{}, err
	} else if n != 1 {
		return TOTPSetup{}, ErrProfileCredentials
	}
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/LibreShelf:" + nickname}
	u.RawQuery = (url.Values{"secret": {secret}, "issuer": {"LibreShelf"}}).Encode()
	return TOTPSetup{Secret: secret, URI: u.String()}, nil
}

// SetProfileTOTP подтверждает новый секрет или отключает его после проверки пароля и действующего кода.
func (s *Store) SetProfileTOTP(ctx context.Context, enable bool, password, code, currentToken string) error {
	var active, pending string
	var until, lastStep int64
	var salt, hash []byte
	id := ProfileID(ctx)
	if err := s.db.QueryRowContext(ctx, `SELECT totp,pending_totp,pending_until,last_totp_step,salt,password_hash FROM member_profiles WHERE id=?
		AND NOT EXISTS(SELECT 1 FROM member_devices WHERE profile_id=member_profiles.id)`, id).
		Scan(&active, &pending, &until, &lastStep, &salt, &hash); err != nil {
		return err
	}
	now := time.Now()
	var secret string
	var step int64
	if enable {
		if active != "" || pending == "" || until <= now.Unix() {
			return errors.New("начните настройку двухфакторной защиты заново")
		}
		step = checkTOTP(pending, code, now)
		if step == 0 {
			return ErrProfileCredentials
		}
		secret = pending
	} else if active == "" || !verifyProfilePassword(password, salt, hash) || checkTOTP(active, code, now) <= lastStep {
		return ErrProfileCredentials
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE member_profiles
		SET totp=?,pending_totp='',pending_until=0,last_totp_step=? WHERE id=? AND totp=? AND pending_totp=? AND last_totp_step=?`,
		secret, step, id, active, pending, lastStep)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrProfileCredentials
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM member_sessions WHERE profile_id=? AND token_sha<>?`, id, profileHash(currentToken)); err != nil {
		return err
	}
	return tx.Commit()
}

func checkTOTP(secret, value string, now time.Time) int64 {
	value = strings.TrimSpace(value)
	if len(value) != 6 {
		return 0
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(key) != 20 {
		return 0
	}
	for _, offset := range []int64{0, -1, 1} {
		step := now.Unix()/30 + offset
		if subtle.ConstantTimeCompare([]byte(totpCode(key, step)), []byte(value)) == 1 {
			return step
		}
	}
	return 0
}

func totpCode(key []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	digest := mac.Sum(nil)
	i := digest[len(digest)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(digest[i:i+4])&0x7fffffff)%1000000)
}

// ProfileSettings возвращает предпочтения чтения без конфигурации компьютера владельца.
func (s *Store) ProfileSettings(ctx context.Context) (config.Config, error) {
	value := config.Default()
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT prefs FROM member_preferences WHERE profile_id=?`, ProfileID(ctx)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
}

// SaveProfileSettings сохраняет только изменяемые читателем предпочтения.
func (s *Store) SaveProfileSettings(ctx context.Context, requested config.Config) (config.Config, error) {
	value := config.Default()
	value.Appearance, value.Reader, value.Library = requested.Appearance, requested.Reader, requested.Library
	if err := value.Validate(); err != nil {
		return value, err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return value, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = s.db.ExecContext(ctx, `INSERT INTO member_preferences(profile_id,prefs) VALUES(?,?)
		ON CONFLICT(profile_id) DO UPDATE SET prefs=excluded.prefs`, ProfileID(ctx), string(data))
	return value, err
}
