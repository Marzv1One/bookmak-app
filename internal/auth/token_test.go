package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func TestTokens(t *testing.T) {
	secret := strings.Repeat("s", 32)
	tokens := NewTokens(secret, time.Hour)
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tokens.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tokens.Verify(raw); err != nil || got != id {
		t.Fatalf("Verify issued token = %s, %v", got, err)
	}
	now := time.Now()
	for _, test := range []struct {
		name   string
		method jwt.SigningMethod
		key    string
		claims jwt.RegisteredClaims
	}{
		{"wrong algorithm", jwt.SigningMethodHS384, secret, jwt.RegisteredClaims{Subject: id.String(), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}},
		{"wrong secret", jwt.SigningMethodHS256, "other-key", jwt.RegisteredClaims{Subject: id.String(), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}},
		{"expired", jwt.SigningMethodHS256, secret, jwt.RegisteredClaims{Subject: id.String(), IssuedAt: jwt.NewNumericDate(now.Add(-time.Hour)), ExpiresAt: jwt.NewNumericDate(now.Add(-time.Minute))}},
		{"missing expiration", jwt.SigningMethodHS256, secret, jwt.RegisteredClaims{Subject: id.String(), IssuedAt: jwt.NewNumericDate(now)}},
		{"missing issued-at", jwt.SigningMethodHS256, secret, jwt.RegisteredClaims{Subject: id.String(), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}},
		{"invalid subject", jwt.SigningMethodHS256, secret, jwt.RegisteredClaims{Subject: "not-a-uuid", IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour))}},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := jwt.NewWithClaims(test.method, test.claims).SignedString([]byte(test.key))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tokens.Verify(raw); err == nil {
				t.Fatal("invalid token accepted")
			}
		})
	}
}
