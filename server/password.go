package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// argon2id with 19 MiB and 2 passes, OWASP's minimum: this has to run on the smallest servers.
// One at a time, so that many sign-ins at once cannot use up the memory.
var hashing sync.Mutex

func derive(password string, salt []byte) []byte {
	hashing.Lock()
	defer hashing.Unlock()
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

// encodePassword returns "argon2id-19m-2$<salt>$<key>".
func encodePassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	e := base64.RawStdEncoding
	return "argon2id-19m-2$" + e.EncodeToString(salt) + "$" + e.EncodeToString(derive(password, salt))
}

func checkPassword(encoded, password string) bool {
	p := strings.Split(encoded, "$")
	if len(p) != 3 || p[0] != "argon2id-19m-2" {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(p[1])
	key, err2 := base64.RawStdEncoding.DecodeString(p[2])
	return err1 == nil && err2 == nil && subtle.ConstantTimeCompare(key, derive(password, salt)) == 1
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
