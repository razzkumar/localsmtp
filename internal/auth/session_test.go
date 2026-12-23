package auth

import (
	"slices"
	"testing"
	"time"
)

func TestSessionRoundTrip(t *testing.T) {
	manager, err := New("secret", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	emails := []string{"plain@x.com", "a|b@x.com", "tag+1@x.com", "50%25@x.com"}
	want := []string{}
	for _, email := range emails {
		normalized, err := NormalizeEmail(email)
		if err != nil {
			t.Fatalf("%s: %v", email, err)
		}
		want = append(want, normalized)
	}

	token, err := manager.IssueEmails(emails, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := manager.Parse(token, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("emails = %q, want %q", got, want)
	}
	if _, err := manager.Parse(token, now.Add(2*time.Hour)); err == nil {
		t.Error("expired session accepted")
	}
	if _, err := manager.Parse(token[:len(token)-2], now); err == nil {
		t.Error("tampered session accepted")
	}
}
