// Command fakeissuer is a throwaway OpenID Connect issuer for
// scripts/smoke-test.sh. It signs one token with a key made at startup and
// writes it to stdout. Never run it anywhere else.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	addr   = "127.0.0.1:8081"
	issuer = "http://" + addr
)

func main() {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	key := jose.JSONWebKey{Key: priv, KeyID: "smoke", Use: "sig", Algorithm: "RS256"}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		log.Fatal(err)
	}
	token, err := jwt.Signed(signer).Claims(map[string]any{
		"iss": issuer, "aud": "doc-renderer-api", "sub": "smoke", "typ": "Bearer",
		"exp":             time.Now().Add(time.Hour).Unix(),
		"resource_access": map[string]any{"doc-renderer-api": map[string]any{"roles": []string{"render"}}},
	}).Serialize()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(token)

	serve := func(path string, v any) {
		http.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(v) })
	}
	serve("/.well-known/openid-configuration", map[string]string{"issuer": issuer, "jwks_uri": issuer + "/keys"})
	serve("/keys", jose.JSONWebKeySet{Keys: []jose.JSONWebKey{key.Public()}})
	log.Fatal(http.ListenAndServe(addr, nil))
}
