package auth

import (
	"strings"
	"testing"
)

func TestPasswordHash(t *testing.T) {
	const password = "wonderful compass 🧭"
	a, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	b, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(a, "$")
	if !strings.HasPrefix(a, "$argon2id$v=19$m=65536,t=3,p=2$") || len(parts) != 6 {
		t.Fatal("missing Argon2id PHC parameters")
	}
	if parts[4] == strings.Split(b, "$")[4] {
		t.Fatal("salts were reused")
	}
	if !VerifyPassword(password, a) || VerifyPassword("incorrect", a) {
		t.Fatal("verification did not distinguish correct and incorrect passwords")
	}
	for _, invalid := range []string{
		"", "$argon2i" + strings.TrimPrefix(a, "$argon2id"),
		strings.Replace(a, "v=19", "v=16", 1),
		strings.Replace(a, "m=65536", "m=4294967295", 1),
		strings.Replace(a, "t=3", "t=0", 1),
		strings.Replace(a, "p=2", "p=0", 1),
		strings.Replace(a, parts[4], "!", 1),
		a[:len(a)-1],
	} {
		if VerifyPassword(password, invalid) {
			t.Errorf("invalid PHC string accepted: %q", invalid)
		}
	}
}
