// Package totp generates RFC 6238 time-based one-time passwords.
package totp

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // RFC 6238 mandates HMAC-SHA1
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// GetToken generates the current TOTP code from an MFA secret key.
func GetToken(secretKey string) (string, error) {
	now := time.Now().UTC().Unix()
	code, err := generateTOTP(secretKey, now)
	if err != nil {
		return "", err
	}

	// Zero-pad to always return 6 digits
	return fmt.Sprintf("%06d", code), nil
}

// normalizeSecret strips the padding, whitespace and dashes that commonly
// appear in copy-pasted or display-formatted secrets.
func normalizeSecret(secretKey string) string {
	secretKey = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '-', '=':
			return -1
		}

		return r
	}, secretKey)

	return strings.ToUpper(secretKey)
}

// generateTOTP function
func generateTOTP(secretKey string, timestamp int64) (uint32, error) {
	// The base32 encoded secret key string is decoded to a byte slice
	base32Decoder := base32.StdEncoding.WithPadding(base32.NoPadding)
	secretKey = normalizeSecret(secretKey)
	if secretKey == "" {
		return 0, fmt.Errorf("empty MFA secret")
	}

	secretBytes, err := base32Decoder.DecodeString(secretKey) // decode
	if err != nil {
		return 0, fmt.Errorf("invalid base32 secret: %w", err)
	}

	// The truncated timestamp / 30 is converted to an 8-byte big-endian
	// unsigned integer slice
	timeBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(timeBytes, uint64(timestamp)/30)

	// The timestamp bytes are concatenated with the decoded secret key
	// bytes. Then a 20-byte SHA-1 hash is calculated from the byte slice
	hash := hmac.New(sha1.New, secretBytes)
	hash.Write(timeBytes) // Concat the timestamp byte slice
	h := hash.Sum(nil)    // Calculate 20-byte SHA-1 digest

	// AND the SHA-1 with 0x0F (15) to get a single-digit offset
	offset := h[len(h)-1] & 0x0F

	// Truncate the SHA-1 by the offset and convert it into a 32-bit
	// unsigned int. AND the 32-bit int with 0x7FFFFFFF (2147483647)
	// to get a 31-bit unsigned int.
	truncatedHash := binary.BigEndian.Uint32(h[offset:offset+4]) & 0x7FFFFFFF

	// Take modulo 1_000_000 to get a 6-digit code
	return truncatedHash % 1_000_000, nil
}
