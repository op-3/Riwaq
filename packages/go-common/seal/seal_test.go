package seal

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestSeal(t *testing.T) {
	b, err := New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s := b.Seal([]byte("smtp password"), "smtp")
	if p, err := b.Open(s, "smtp"); err != nil || string(p) != "smtp password" {
		t.Fatal(p, err)
	}
	if _, err := b.Open(s, "ldap"); err == nil {
		t.Fatal("opened in the wrong context")
	}
	s[len(s)-1] ^= 1
	if _, err := b.Open(s, "smtp"); err == nil {
		t.Fatal("opened after tampering")
	}
	if _, err := New("c2hvcnQ="); err == nil {
		t.Fatal("short key accepted")
	}
}
