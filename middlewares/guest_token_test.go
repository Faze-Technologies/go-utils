package middlewares

import (
	"testing"

	"github.com/golang-jwt/jwt/v4"
)

func TestIsGuestToken(t *testing.T) {
	cases := []struct {
		name   string
		claims jwt.MapClaims
		want   bool
	}{
		{"typed child", jwt.MapClaims{"type": "child", "data": map[string]interface{}{"id": "c1"}}, true},
		{"legacy child (deviceId)", jwt.MapClaims{"data": map[string]interface{}{"id": "c1", "deviceId": "d1"}}, true},
		{"real user", jwt.MapClaims{"data": map[string]interface{}{"id": "u1", "email": "a@b.c"}}, false},
		{"explicit non-child type wins", jwt.MapClaims{"type": "user", "data": map[string]interface{}{"id": "u1", "deviceId": "d1"}}, false},
		{"no data", jwt.MapClaims{}, false},
	}
	for _, c := range cases {
		if got := isGuestToken(c.claims); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
