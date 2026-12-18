package middlewares

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
	"time"

	"github.com/Faze-Technologies/go-utils/logs"
	"github.com/golang-jwt/jwt/v4"
	"github.com/spf13/viper"
)

func testKeyPair(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return priv, string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestAuthPublicKeyPrefersJWTPublicKey(t *testing.T) {
	t.Cleanup(viper.Reset)
	viper.Set("auth_public_key", "legacy")
	if got := AuthPublicKey(); got != "legacy" {
		t.Fatalf("got %q, want legacy fallback", got)
	}
	viper.Set("authPublicKey", "duplicate")
	if got := AuthPublicKey(); got != "duplicate" {
		t.Fatalf("got %q, want authPublicKey fallback", got)
	}
	viper.Set("jwt", map[string]interface{}{"public_key": "primary"})
	if got := AuthPublicKey(); got != "primary" {
		t.Fatalf("got %q, want jwt.public_key", got)
	}
}

func TestVerifyTokenSignatureOnlyAcceptsRS256(t *testing.T) {
	t.Cleanup(viper.Reset)
	logs.NewLogger()
	priv, pub := testKeyPair(t)
	viper.Set("jwt", map[string]interface{}{"public_key": pub})
	claims := jwt.MapClaims{"data": map[string]interface{}{"id": "u1"}, "exp": time.Now().Add(time.Minute).Unix()}

	valid, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, sErr := verifyTokenSignature(context.Background(), valid); sErr != nil {
		t.Fatalf("valid RS256 token rejected: %v", sErr)
	}

	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	body := enc(`{"data":{"id":"attacker"},"exp":9999999999}`)

	hsInput := enc(`{"alg":"HS256","typ":"JWT"}`) + "." + body
	mac := hmac.New(sha256.New, []byte(pub))
	mac.Write([]byte(hsInput))
	forged := map[string]string{
		"HS256 signed with public key": hsInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		"alg none":                     enc(`{"alg":"none","typ":"JWT"}`) + "." + body + ".",
	}
	for name, tok := range forged {
		if _, sErr := verifyTokenSignature(context.Background(), tok); sErr == nil {
			t.Errorf("%s: forged token accepted", name)
		}
	}
}
