package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const keyID = "dev-idp-ed25519-1"

type storedKey struct {
	Kid        string `json:"kid"`
	PrivateKey string `json:"private_key_b64"`
	PublicKey  string `json:"public_key_b64"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) < 3 {
		return errors.New("usage: dev-idp init <dir> | serve <dir> <addr> <cert> <key> | mint <dir> <iss> <aud> <sub> <ttl-sec>")
	}
	switch os.Args[1] {
	case "init":
		if len(os.Args) != 3 {
			return errors.New("usage: dev-idp init <dir>")
		}
		return cmdInit(os.Args[2])
	case "serve":
		if len(os.Args) != 6 {
			return errors.New("usage: dev-idp serve <dir> <addr> <cert> <key>")
		}
		return cmdServe(os.Args[2], os.Args[3], os.Args[4], os.Args[5])
	case "mint":
		if len(os.Args) != 7 {
			return errors.New("usage: dev-idp mint <dir> <iss> <aud> <sub> <ttl-sec>")
		}
		ttl, err := strconv.ParseInt(os.Args[6], 10, 64)
		if err != nil || ttl <= 0 {
			return errors.New("ttl-sec must be positive")
		}
		return cmdMint(os.Args[2], os.Args[3], os.Args[4], os.Args[5], ttl)
	default:
		return errors.New("unknown subcommand")
	}
}

func cmdInit(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	keyPath := filepath.Join(dir, "idp.key.json")
	if _, err := os.Stat(keyPath); err == nil {
		return nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	sk := storedKey{
		Kid:        keyID,
		PrivateKey: base64.RawURLEncoding.EncodeToString(priv),
		PublicKey:  base64.RawURLEncoding.EncodeToString(pub),
	}
	raw, err := json.MarshalIndent(sk, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, raw, 0600); err != nil {
		return err
	}
	jwks := map[string]any{
		"keys": []map[string]any{{
			"kty": "OKP",
			"crv": "Ed25519",
			"alg": "EdDSA",
			"use": "sig",
			"kid": keyID,
			"x":   sk.PublicKey,
		}},
	}
	jwksRaw, err := json.MarshalIndent(jwks, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "jwks.json"), jwksRaw, 0644)
}

func cmdServe(dir, addr, certFile, keyFile string) error {
	jwksBytes, err := os.ReadFile(filepath.Join(dir, "jwks.json"))
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(jwksBytes)
	})
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS13},
	}
	_ = x509.NewCertPool()
	return srv.ListenAndServeTLS(certFile, keyFile)
}

func cmdMint(dir, iss, aud, sub string, ttlSec int64) error {
	raw, err := os.ReadFile(filepath.Join(dir, "idp.key.json"))
	if err != nil {
		return err
	}
	var sk storedKey
	if err := json.Unmarshal(raw, &sk); err != nil {
		return err
	}
	privBytes, err := base64.RawURLEncoding.DecodeString(sk.PrivateKey)
	if err != nil {
		return err
	}
	priv := ed25519.PrivateKey(privBytes)
	now := time.Now().Unix()
	headerJSON, _ := json.Marshal(map[string]string{
		"alg": "EdDSA",
		"typ": "JWT",
		"kid": sk.Kid,
	})
	claimsJSON, _ := json.Marshal(map[string]any{
		"iss": iss,
		"aud": aud,
		"sub": sub,
		"nbf": now - 5,
		"iat": now,
		"exp": now + ttlSec,
	})
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	sig := ed25519.Sign(priv, []byte(signingInput))
	fmt.Println(signingInput + "." + base64.RawURLEncoding.EncodeToString(sig))
	return nil
}
