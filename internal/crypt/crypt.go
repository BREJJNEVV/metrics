// Package crypt реализует гибридное шифрование RSA-OAEP + AES-256-GCM.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// Encrypt шифрует данные публичным ключом получателя.
func Encrypt(plaintext []byte, pub *rsa.PublicKey) ([]byte, error) {
	aesKey := make([]byte, 32)
	if _, err := rand.Read(aesKey); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, plaintext, nil) // nonce в начале

	wrapped, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, aesKey, nil)
	if err != nil {
		return nil, err
	}

	out := make([]byte, 2+len(wrapped)+len(sealed))
	binary.BigEndian.PutUint16(out[:2], uint16(len(wrapped)))
	copy(out[2:], wrapped)
	copy(out[2+len(wrapped):], sealed)
	return out, nil
}

// Decrypt расшифровывает сообщение приватным ключом.
func Decrypt(data []byte, priv *rsa.PrivateKey) ([]byte, error) {
	if len(data) < 2 {
		return nil, errors.New("crypt: message too short")
	}
	n := int(binary.BigEndian.Uint16(data[:2]))
	if len(data) < 2+n {
		return nil, errors.New("crypt: bad envelope")
	}
	aesKey, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, priv, data[2:2+n], nil)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sealed := data[2+n:]
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("crypt: ciphertext too short")
	}
	nonce, ct := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, nil) // подмена тела → ошибка тега
}

// LoadPublicKey читает публичный RSA-ключ из PEM (PUBLIC KEY / RSA PUBLIC KEY / CERTIFICATE).
func LoadPublicKey(path string) (*rsa.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("crypt: no PEM block in public key file")
	}
	var pubAny any
	switch block.Type {
	case "PUBLIC KEY":
		pubAny, err = x509.ParsePKIXPublicKey(block.Bytes)
	case "RSA PUBLIC KEY":
		pubAny, err = x509.ParsePKCS1PublicKey(block.Bytes)
	case "CERTIFICATE": // можно отдать агенту cert.pem из первого примера
		var cert *x509.Certificate
		if cert, err = x509.ParseCertificate(block.Bytes); err == nil {
			pubAny = cert.PublicKey
		}
	default:
		return nil, fmt.Errorf("crypt: unexpected PEM type %q", block.Type)
	}
	if err != nil {
		return nil, err
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("crypt: public key is not RSA")
	}
	return pub, nil
}

// LoadPrivateKey читает приватный RSA-ключ из PEM (PKCS#1 или PKCS#8).
func LoadPrivateKey(path string) (*rsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("crypt: no PEM block in private key file")
	}
	switch block.Type {
	case "RSA PRIVATE KEY": // как private.pem из первого примера
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		priv, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("crypt: private key is not RSA")
		}
		return priv, nil
	default:
		return nil, fmt.Errorf("crypt: unexpected PEM type %q", block.Type)
	}
}
