package attestation

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
)

// StateEntryMessage builds the canonical domain-separated payload signed for
// each hash-chained entry in a compact DevLoop state log.
func StateEntryMessage(repo string, issue int, prev string, eventJSON []byte) []byte {
	prefix := fmt.Sprintf("devloop/state-log/v1\x00%s\x00%d\x00%s\x00", repo, issue, prev)
	out := make([]byte, 0, len(prefix)+len(eventJSON))
	out = append(out, prefix...)
	out = append(out, eventJSON...)
	return out
}

func parseStatePrivateKey(privatePEM []byte) (crypto.Signer, error) {
	block, _ := pem.Decode(privatePEM)
	if block == nil {
		return nil, errors.New("expected PEM private key")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("expected RSA or Ed25519 private key")
	}
	switch k := parsed.(type) {
	case ed25519.PrivateKey:
		return k, nil
	case *rsa.PrivateKey:
		return k, nil
	default:
		return nil, errors.New("expected RSA or Ed25519 private key")
	}
}

// SignState signs message with an RSA (PKCS#1 or PKCS#8) or Ed25519 (PKCS#8) PEM private key.
func SignState(privatePEM, message []byte) ([]byte, error) {
	signer, err := parseStatePrivateKey(privatePEM)
	if err != nil {
		return nil, err
	}
	switch k := signer.(type) {
	case ed25519.PrivateKey:
		return ed25519.Sign(k, message), nil
	case *rsa.PrivateKey:
		sum := sha256.Sum256(message)
		return rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	default:
		return nil, errors.New("unsupported state signing key")
	}
}

// DerivePublicPEM encodes the PKIX public key corresponding to an RSA or Ed25519 private PEM.
func DerivePublicPEM(privatePEM []byte) (string, error) {
	signer, err := parseStatePrivateKey(privatePEM)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// VerifyState verifies a signature produced by SignState using an RSA or Ed25519 public PEM.
func VerifyState(publicPEM string, message, signature []byte) bool {
	block, _ := pem.Decode([]byte(publicPEM))
	if block == nil {
		return false
	}
	if pub, err := x509.ParsePKCS1PublicKey(block.Bytes); err == nil {
		sum := sha256.Sum256(message)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) == nil
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return false
	}
	switch pub := parsed.(type) {
	case ed25519.PublicKey:
		return ed25519.Verify(pub, message, signature)
	case *rsa.PublicKey:
		sum := sha256.Sum256(message)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) == nil
	default:
		return false
	}
}
