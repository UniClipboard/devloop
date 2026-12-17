package attestation

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func TestStateSigningEd25519AndRSA(t *testing.T) {
	msg := StateEntryMessage("example/project", 17, "", []byte(`{"action":"create","revision":0}`))

	// Ed25519 round-trip
	_, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edDER, err := x509.MarshalPKCS8PrivateKey(edPriv)
	if err != nil {
		t.Fatal(err)
	}
	edPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edDER})
	edPub, err := DerivePublicPEM(edPEM)
	if err != nil {
		t.Fatal(err)
	}
	edSig, err := SignState(edPEM, msg)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyState(edPub, msg, edSig) {
		t.Fatal("expected Ed25519 signature to verify")
	}
	if VerifyState(edPub, append(msg, '!'), edSig) {
		t.Fatal("tampered message must fail Ed25519 verification")
	}

	// RSA PKCS#1 (GitHub App private key format) round-trip
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaPriv)})
	rsaPub, err := DerivePublicPEM(rsaPEM)
	if err != nil {
		t.Fatal(err)
	}
	rsaSig, err := SignState(rsaPEM, msg)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyState(rsaPub, msg, rsaSig) {
		t.Fatal("expected RSA signature to verify")
	}
	if VerifyState(edPub, msg, rsaSig) {
		t.Fatal("cross-key verification must fail")
	}
}
