package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHash(t *testing.T) {
	hash, err := HashPassword("secret")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hash == "secret" {
		t.Fatal("hash must not equal plaintext")
	}
	if !CheckPassword(hash, "secret") {
		t.Fatal("correct password rejected")
	}
	if CheckPassword(hash, "wrong") {
		t.Fatal("wrong password accepted")
	}
}

func TestSessionRoundTrip(t *testing.T) {
	secret := []byte("test-secret")
	s := NewSessions(secret, time.Hour)

	tok := s.New("admin")
	user, ok := s.Verify(tok)
	if !ok || user != "admin" {
		t.Fatalf("Verify = %q, %v; want admin, true", user, ok)
	}

	tampered := tok[:len(tok)-1] + "0"
	if tampered == tok {
		tampered = tok[:len(tok)-1] + "1"
	}
	if _, ok := s.Verify(tampered); ok {
		t.Fatal("tampered token accepted")
	}

	other := NewSessions([]byte("other-secret"), time.Hour)
	if _, ok := other.Verify(tok); ok {
		t.Fatal("token accepted with different secret")
	}

	expired := NewSessions(secret, -time.Hour)
	if _, ok := expired.Verify(expired.New("admin")); ok {
		t.Fatal("expired token accepted")
	}
}

func TestCSRFStableAndBound(t *testing.T) {
	s := NewSessions([]byte("test-secret"), time.Hour)
	a, b := s.New("admin"), s.New("admin-2")
	// Ensure tokens differ even if created in same second.
	if a == b {
		t.Fatal("expected distinct tokens")
	}
	if s.CSRF(a) != s.CSRF(a) {
		t.Fatal("CSRF not deterministic")
	}
	if s.CSRF(a) == s.CSRF(b) {
		t.Fatal("CSRF not bound to token")
	}
	if s.CSRF(a) == a || len(s.CSRF(a)) != 32 {
		t.Fatal("unexpected CSRF form")
	}
}

func TestGenerateAPIKey(t *testing.T) {
	k1, err := GenerateAPIKey()
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	k2, err := GenerateAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(k1, "upd_") || len(k1) != 52 {
		t.Fatalf("unexpected key format: %q (len %d)", k1, len(k1))
	}
	if k1 == k2 {
		t.Fatal("keys must differ")
	}
}
