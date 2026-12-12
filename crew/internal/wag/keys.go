// Package wag implements the workload side of the Workload Authorization
// Grant (WAG-CONTRACT.md): Crew is a Workload Identity Provider. At startup
// it holds an RSA signing key, signs a short-lived oauth-wag+jwt assertion
// per agent role and exchanges it at Windshift's token endpoint for a
// least-privilege access token, which replaces the shared env tokens while
// the windshift.wag.enabled flag is on.
package wag

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
)

const (
	// SigningKeyFile and PublicJWKFile are the persisted key pair names
	// inside crew's state directory (WAG-CONTRACT.md §2).
	SigningKeyFile = "wag-signing-key.pem"
	PublicJWKFile  = "wag-public.jwks.json"

	rsaKeyBits = 2048
)

// KeyStore is the WiP signing key: the private key plus its stable id (kid).
type KeyStore struct {
	Private *rsa.PrivateKey
	Kid     string
}

// EnsureKey returns the signing key for dataDir, generating and persisting
// it when missing: wag-signing-key.pem (PKCS#8 PEM) and wag-public.jwks.json
// (the public JWK set Windshift verifies assertions with). Key generation is
// flag-independent so provisioning can register the key while the grant is
// off.
func EnsureKey(dataDir string) (*KeyStore, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	pemPath := filepath.Join(dataDir, SigningKeyFile)
	if raw, err := os.ReadFile(pemPath); err == nil { //nolint:gosec // operator-supplied state dir
		ks, err := loadKey(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pemPath, err)
		}
		if err := writeJWKS(filepath.Join(dataDir, PublicJWKFile), ks); err != nil {
			return nil, err
		}
		return ks, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	key, err := rsa.GenerateKey(rand.Reader, rsaKeyBits)
	if err != nil {
		return nil, fmt.Errorf("wag: generate RSA key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("wag: encode key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})

	// Create exclusively: two crew processes may start at once, and the
	// first one to create the file wins.
	f, err := os.OpenFile(pemPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // key material
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			raw, rerr := os.ReadFile(pemPath)
			if rerr != nil {
				return nil, rerr
			}
			ks, lerr := loadKey(raw)
			if lerr != nil {
				return nil, fmt.Errorf("%s: %w", pemPath, lerr)
			}
			return ks, writeJWKS(filepath.Join(dataDir, PublicJWKFile), ks)
		}
		return nil, err
	}
	if _, werr := f.Write(pemBytes); werr != nil {
		_ = f.Close()
		return nil, werr
	}
	if cerr := f.Close(); cerr != nil {
		return nil, cerr
	}
	ks := &KeyStore{Private: key, Kid: Thumbprint(&key.PublicKey)}
	if err := writeJWKS(filepath.Join(dataDir, PublicJWKFile), ks); err != nil {
		return nil, err
	}
	return ks, nil
}

func loadKey(pemBytes []byte) (*KeyStore, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PKCS#8 private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("expected an RSA private key, got %T", parsed)
	}
	return &KeyStore{Private: key, Kid: Thumbprint(&key.PublicKey)}, nil
}

// publicJWK is the public key in JSON Web Key Set form (WAG-CONTRACT.md §2).
type publicJWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

func writeJWKS(path string, ks *KeyStore) error {
	pub := &ks.Private.PublicKey
	set := struct {
		Keys []publicJWK `json:"keys"`
	}{Keys: []publicJWK{{
		Kty: "RSA", Use: "sig", Alg: "RS256", Kid: ks.Kid,
		N: base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		E: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}}}
	data, err := json.Marshal(set)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Thumbprint returns the key id: the RFC 7638 JWK thumbprint of the public
// key (SHA-256 over the canonical {"e","kty","n"} members), base64url. It is
// stable per key and matches what a JWKs consumer derives.
func Thumbprint(pub *rsa.PublicKey) string {
	n := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
	sum := sha256.Sum256([]byte(fmt.Sprintf(`{"e":"%s","kty":"RSA","n":"%s"}`, e, n)))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
