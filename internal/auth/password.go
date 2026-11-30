package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	memoryKiB   = 64 * 1024
	iterations  = 3
	parallelism = 2
	saltLen     = 16
	keyLen      = 32
)

var phcBase64 = base64.RawStdEncoding.Strict()

func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	digest := argon2.IDKey([]byte(password), salt, iterations, memoryKiB, parallelism, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memoryKiB, iterations, parallelism,
		phcBase64.EncodeToString(salt), phcBase64.EncodeToString(digest)), nil
}

// VerifyPassword accepts current hashes and hashes using other bounded Argon2id
// parameters. Bound all work before calling the KDF, even for corrupt rows.
func VerifyPassword(password, encoded string) bool {
	if len(encoded) > 256 {
		return false
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return false
	}
	mem := phcParam(params[0], "m=", 128*1024)
	time := phcParam(params[1], "t=", 4)
	threads := phcParam(params[2], "p=", 4)
	if threads == 0 || time == 0 || mem < 8*threads {
		return false
	}
	salt, saltErr := phcBase64.DecodeString(parts[4])
	want, keyErr := phcBase64.DecodeString(parts[5])
	if saltErr != nil || keyErr != nil || len(salt) < 16 || len(salt) > 32 || len(want) != keyLen {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, time, mem, uint8(threads), keyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

func phcParam(part, prefix string, max uint32) uint32 {
	value, ok := strings.CutPrefix(part, prefix)
	if !ok {
		return 0
	}
	n, err := strconv.ParseUint(value, 10, 32)
	if err != nil || n > uint64(max) {
		return 0
	}
	return uint32(n)
}

// BurnDummyPassword runs the same KDF as a current password hash. Its result is
// never accepted; these fixed bytes only stand in for the missing account row.
func BurnDummyPassword(password string) {
	VerifyPassword(password, "$argon2id$v=19$m=65536,t=3,p=2$hAogjmRa8yBysb0TtNSJgQ$jml8mZ7UOiaSZh4P8Z1bELypcPdbyKqA5ZECF+K4zhU")
}
