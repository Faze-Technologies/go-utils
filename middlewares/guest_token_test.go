package middlewares

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"github.com/spf13/viper"
	"go.uber.org/zap"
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

func TestRejectGuestLogOnlyByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/x", nil)
	m := &Middlewares{Logger: zap.NewNop()}
	guest := jwt.MapClaims{"type": "child"}
	user := jwt.MapClaims{"data": map[string]interface{}{"id": "u1"}}

	t.Cleanup(func() { viper.Set(GuestTokenEnforceConfig, false) })
	viper.Set(GuestTokenEnforceConfig, false)
	if m.rejectGuest(c, guest) {
		t.Error("guest token must be accepted (log-only) when auth.rejectGuestTokens is unset")
	}

	viper.Set(GuestTokenEnforceConfig, true)
	if !m.rejectGuest(c, guest) {
		t.Error("guest token must be rejected when auth.rejectGuestTokens=true")
	}
	if m.rejectGuest(c, user) {
		t.Error("real-user token must never be rejected")
	}
}
