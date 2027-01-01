package auth

import (
	"crypto/sha256"
	"crypto/subtle"
)

// Codes sent by email are drawn like the pairing codes (see NewUserCode): eight letters that are easy to copy by hand,
// so that a person in the middle of pairing a watch types the code into the page they have open and is not thrown out of
// it by a link. 25 billion combinations, an hour to live and a limit on attempts make guessing hopeless.

// NewEmailCode returns a fresh code in the form written in the email, and the hash that is stored.
func NewEmailCode() (display string, hash []byte, err error) {
	display, canonical, err := NewUserCode()
	if err != nil {
		return "", nil, err
	}
	return display, hashEmailCode(canonical), nil
}

// EmailCodeMatches reports whether what a person typed is the code with that hash.
func EmailCodeMatches(typed string, hash []byte) bool {
	canonical, ok := ParseUserCode(typed)
	return ok && subtle.ConstantTimeCompare(hashEmailCode(canonical), hash) == 1
}

func hashEmailCode(canonical string) []byte {
	sum := sha256.Sum256([]byte("email-code:" + canonical))
	return sum[:]
}
