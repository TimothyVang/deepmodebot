package rt

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
)

// SHA256 returns the SHA-256 digest of data.
func SHA256(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

// SHA1 returns the SHA-1 digest of data, for formats that name things by it.
func SHA1(data []byte) []byte {
	sum := sha1.Sum(data)
	return sum[:]
}

// HMAC returns the HMAC-SHA256 tag of data.
func HMAC(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

// HMACVerify reports whether tag is the HMAC-SHA256 tag of data.
func HMACVerify(key, data, tag []byte) bool { return hmac.Equal(HMAC(key, data), tag) }

// SameSecret compares two secrets without showing where they differ.
func SameSecret(a, b []byte) bool { return subtle.ConstantTimeCompare(a, b) == 1 }

// Ed25519Sign signs message with the key made from a 32-byte seed.
func Ed25519Sign(seed, message []byte) []byte {
	return ed25519.Sign(ed25519.NewKeyFromSeed(seed), message)
}

// Ed25519Verify reports whether signature is valid for message under key.
func Ed25519Verify(key, message, signature []byte) bool {
	return len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message, signature)
}
