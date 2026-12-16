package crypt

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"testing"
)

func TestEncryptDecrypt(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pub := &priv.PublicKey

	msg := []byte("hello metrics")
	ct, err := Encrypt(msg, pub)
	if err != nil {
		t.Fatal(err)
	}

	pt, err := Decrypt(ct, priv)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(pt, msg) {
		t.Fatalf("got %q, want %q", pt, msg)
	}
}

func TestDecryptWrongKey(t *testing.T) {
	priv1, _ := rsa.GenerateKey(rand.Reader, 2048)
	priv2, _ := rsa.GenerateKey(rand.Reader, 2048)

	ct, _ := Encrypt([]byte("secret"), &priv1.PublicKey)
	if _, err := Decrypt(ct, priv2); err == nil {
		t.Fatal("decrypt with wrong key should fail")
	}
}

func TestDecryptTampered(t *testing.T) {
	priv, _ := rsa.GenerateKey(rand.Reader, 2048)

	ct, _ := Encrypt([]byte("data"), &priv.PublicKey)
	ct[len(ct)-1] ^= 0xff

	if _, err := Decrypt(ct, priv); err == nil {
		t.Fatal("decrypt of tampered data should fail")
	}
}

func TestDecryptTooShort(t *testing.T) {
	priv, _ := rsa.GenerateKey(rand.Reader, 2048)

	if _, err := Decrypt([]byte{}, priv); err == nil {
		t.Fatal("decrypt of empty data should fail")
	}
	if _, err := Decrypt([]byte{0}, priv); err == nil {
		t.Fatal("decrypt of 1-byte data should fail")
	}
}
