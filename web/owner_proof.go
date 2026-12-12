package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
)

const MobileOwnerProofPath = "/api/v1/auth/owner-proof"
const MobileOwnerProofEncodedSize = 43

// DecodeMobileOwnerProofValue разбирает каноническое 256-битное значение протокола.
func DecodeMobileOwnerProofValue(value string) (out [sha256.Size]byte, ok bool) {
	if len(value) != MobileOwnerProofEncodedSize {
		return out, false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(decoded) != len(out) {
		return out, false
	}
	copy(out[:], decoded)
	return out, true
}

// MobileOwnerProof связывает одноразовый запрос владельца с ключом сертификата HTTPS.
func MobileOwnerProof(secret, nonce, spki [sha256.Size]byte) [sha256.Size]byte {
	mac := hmac.New(sha256.New, secret[:])
	_, _ = mac.Write([]byte("LibreShelf mobile owner HTTPS proof v1\x00"))
	_, _ = mac.Write(nonce[:])
	_, _ = mac.Write(spki[:])
	return [sha256.Size]byte(mac.Sum(nil))
}
