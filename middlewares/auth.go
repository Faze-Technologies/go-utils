package middlewares

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Faze-Technologies/go-utils/cache"
	"github.com/Faze-Technologies/go-utils/config"
	"github.com/Faze-Technologies/go-utils/logs"
	"github.com/Faze-Technologies/go-utils/request"
	"github.com/gin-gonic/gin"
	"github.com/go-resty/resty/v2"
	"github.com/goccy/go-json"
	"github.com/golang-jwt/jwt/v4"
	"go.uber.org/zap"
)

type Middlewares struct {
	Cache  *cache.Cache
	Logger *zap.Logger
}

func InitializeMiddlewares(cache *cache.Cache, logger *zap.Logger) *Middlewares {
	return &Middlewares{
		Cache:  cache,
		Logger: logger,
	}
}

type contextKey string

const userContextKey contextKey = "user"

type UserDetails struct {
	Id            string                 `json:"id"`
	Email         string                 `json:"email"`
	EmailVerified bool                   `json:"emailVerified"`
	HasPassword   bool                   `json:"hasPassword"`
	Mobile        string                 `json:"mobile"`
	GoogleId      string                 `json:"googleId"`
	TwitterId     string                 `json:"twitterId"`
	ExternalId    string                 `json:"externalId"`
	MfaMethod     string                 `json:"mfaMethod"`
	Metadata      map[string]interface{} `json:"metadata"`
	KycStatus     bool                   `json:"kycStatus"`
	KycCountry    string                 `json:"kycCountry"`
	CreatedAt     string                 `json:"createdAt"`
	UpdatedAt     string                 `json:"updatedAt"`
	Segments      []string               `json:"segments"`
}

func GetAuthUser(c *gin.Context) (*UserDetails, *request.ServiceError) {
	user, ok := c.Request.Context().Value(userContextKey).(UserDetails)
	if !ok {
		return nil, request.CreateUnauthorizedError(nil, "User is not authenticated")
	}
	return &user, nil
}

func verifyTokenSignature(ctx context.Context, token string) (*jwt.Token, *request.ServiceError) {
	logger := logs.WithContext(ctx)
	// New shape: camelCase "authPublicKey", the key the shared secretConfig blob
	// carries. Old shape: snake_case "auth_public_key", still present in the
	// static CONFIG blobs of services not yet migrated (e.g. spinner-bff-service
	// on dev-gcp). Support both so an unmigrated service keeps validating tokens.
	publicKey := config.GetString("authPublicKey")
	if publicKey == "" {
		publicKey = config.GetString("auth_public_key")
	}
	publicKeyBytes := []byte(publicKey)

	publicKeyParsed, err := jwt.ParseRSAPublicKeyFromPEM(publicKeyBytes)
	if err != nil {
		logger.Error("Error parsing public key", zap.Error(err))
		return nil, request.CreateInternalServerError(err)
	}

	parsedToken, err := jwt.Parse(token, func(token *jwt.Token) (interface{}, error) {
		return publicKeyParsed, nil
	})
	if err != nil {
		logger.Error("Error parsing token", zap.Error(err))
		return nil, request.CreateUnauthorizedError(err, "Invalid Access Token")
	}
	if !parsedToken.Valid {
		return nil, request.CreateUnauthorizedError(err, "Invalid Access Token")
	}
	return parsedToken, nil
}

type KYCAPIResponse struct {
	Success   bool                   `json:"success"`
	ErrorCode int                    `json:"error_code"`
	Message   string                 `json:"message"`
	Data      map[string]interface{} `json:"data"`
}

func (m *Middlewares) verifyKYCStatus(ctx context.Context, userId string, ip string, tokenKycStatus bool, tokenCountry string) (bool, string, error) {
	logger := m.Logger

	if tokenKycStatus && tokenCountry != "" {
		return true, tokenCountry, nil
	}

	cacheKey := fmt.Sprintf("kyc:status_country:%s", userId)
	cachedStatus, err := m.Cache.Get(ctx, cacheKey)
	var cacheData map[string]interface{}
	if err == nil && cachedStatus != "" {
		logger.Debug("KYC status found in cache", zap.String("userId", userId), zap.String("status", cachedStatus))
		err = json.Unmarshal([]byte(cachedStatus), &cacheData)
		if err != nil {
			logger.Error("Error unmarshalling cached KYC status", zap.Error(err))
			return false, "", fmt.Errorf("unmarshal cached KYC status: %w", err)
		}
		kycStatus, ok := cacheData["kycStatus"].(bool)
		if !ok {
			return false, "", fmt.Errorf("cached KYC status is not a boolean")
		}
		country, ok := cacheData["kycCountry"].(string)
		if !ok {
			return false, "", fmt.Errorf("cached KYC country is not a string")
		}
		return kycStatus, country, nil
	}

	logger.Debug("KYC status not in cache, calling API", zap.String("userId", userId))
	baseURL := config.GetServiceURL("kycService")
	url := fmt.Sprintf("%s/kyc/getKycStatusAndCountry", baseURL)

	client := resty.New().
		SetTimeout(10*time.Second).
		SetHeader("Content-Type", "application/json")

	var kycResponse KYCAPIResponse

	resp, err := client.R().
		SetContext(ctx).
		SetQueryParam("id", userId).
		SetQueryParam("ip", ip).
		SetResult(&kycResponse).
		Get(url)

	if err != nil {
		logger.Error("Request to KYC service failed", zap.String("url", url), zap.String("userId", userId), zap.Error(err))
		return false, "",fmt.Errorf("request failed: %w", err)
	}

	if !resp.IsSuccess() {
		logger.Error("HTTP error from KYC service", zap.Int("statusCode", resp.StatusCode()), zap.String("body", resp.String()))
		return false, "",fmt.Errorf("HTTP %d: %s", resp.StatusCode(), resp.String())
	}

	kycData := kycResponse.Data
	status, statusOk := kycData["status"].(string)
	verified, verifiedOk := kycData["verified"].(string)
	var kycCountry string
	isVerified := false
	if (statusOk && status == "completed") || (verifiedOk && verified == "completed") {
		isVerified = true
		kycedUser, _ := kycData["user"].(map[string]interface{})
		kycCountry, _ = kycedUser["country"].(string)
		logger.Info("KYC verified user", zap.String("userId", userId))
	} else {
		logger.Info("KYC not verified", zap.String("userId", userId), zap.String("status", status), zap.String("verified", verified))
	}

	var cacheDuration time.Duration
	if isVerified {
		cacheDuration = 2 * time.Hour
	} else {
		cacheDuration = 5 * time.Minute
	}

	newCache := map[string]interface{}{
		"kycStatus":  isVerified,
		"kycCountry": kycCountry,
	}

	cacheStr, err := json.Marshal(newCache)
	if err != nil {
		logger.Error("Error marshalling KYC cache", zap.Error(err))
		return false, "", fmt.Errorf("marshal KYC cache: %w", err)
	}

	err = m.Cache.Set(ctx, cacheKey, string(cacheStr), cacheDuration)
	if err != nil {
		logger.Error("Error caching KYC status", zap.Error(err))
		// Don't fail the request if caching fails
	}

	logger.Info("KYC status fetched and cached",
		zap.String("userId", userId),
		zap.Bool("kycStatus", isVerified),
		zap.Duration("cacheDuration", cacheDuration))

	return isVerified, kycCountry, nil
}

// isGuestToken reports whether the claims belong to a guest (child) token
// issued by new-auth-service: either the explicit type=child claim, or (for
// tokens issued before that claim existed) a non-empty data.deviceId, which
// real-user tokens never carry. Guest tokens share the signing key with
// real-user tokens, so they must be rejected explicitly where a real user is required.
func isGuestToken(claims jwt.MapClaims) bool {
	if typ, _ := claims["type"].(string); typ != "" {
		return typ == "child"
	}
	if d, ok := claims["data"].(map[string]interface{}); ok {
		if deviceId, _ := d["deviceId"].(string); deviceId != "" {
			return true
		}
	}
	return false
}

// GuestTokenEnforceConfig is the config key that switches guest-token handling
// from log-only (default, false) to enforcing (true).
const GuestTokenEnforceConfig = "auth.rejectGuestTokens"

// rejectGuest reports whether the request carries a guest token that must be
// refused. By default (auth.rejectGuestTokens unset/false) it only logs the
// request and returns false, so existing behaviour is unchanged while the
// logs show whether any legitimate caller relies on guest tokens.
func (m *Middlewares) rejectGuest(c *gin.Context, claims jwt.MapClaims) bool {
	if !isGuestToken(claims) {
		return false
	}
	enforce := config.GetBool(GuestTokenEnforceConfig)
	if m.Logger != nil {
		m.Logger.Warn("guest token presented to user-authenticated route",
			zap.String("method", c.Request.Method),
			zap.String("route", c.FullPath()),
			zap.Bool("enforced", enforce))
	}
	return enforce
}

func (m *Middlewares) AuthenticateUser(c *gin.Context) {
	accessToken := c.Request.Header.Get("Authorization")
	if accessToken == "" {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	token, sErr := verifyTokenSignature(c.Request.Context(), accessToken)
	if sErr != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	jwtClaims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	if m.rejectGuest(c, jwtClaims) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	claimsData, ok := jwtClaims["data"]
	if !ok {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	jsonBytes, err := json.Marshal(claimsData)
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	var user UserDetails
	err = json.Unmarshal(jsonBytes, &user)
	if err != nil {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	clientIP := c.ClientIP()

	verifiedKycStatus, country, err := m.verifyKYCStatus(c.Request.Context(), user.Id, clientIP, user.KycStatus, user.KycCountry)
	if err != nil {
		m.Logger.Error("Error verifying KYC status", zap.String("userId", user.Id), zap.Error(err))
		verifiedKycStatus = user.KycStatus
	}

	user.KycStatus = verifiedKycStatus
	user.KycCountry = country

	ctx := context.WithValue(c.Request.Context(), userContextKey, user)
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}

// AuthenticateUserOptional is a best-effort variant of AuthenticateUser:
// if the request carries a valid Authorization token, the user is parsed,
// KYC verified, and stored in the context exactly as AuthenticateUser does.
// If the header is missing, the token is invalid, or any parsing/KYC step
// fails, we silently skip the context-set and call c.Next(). Downstream
// handlers can then call GetAuthUser to detect the auth state — a non-nil
// user means a valid token was supplied; a ServiceError means either no
// token or an unusable one. Either is acceptable on routes that wrap with
// this middleware.
func (m *Middlewares) AuthenticateUserOptional(c *gin.Context) {
	accessToken := c.Request.Header.Get("Authorization")
	if accessToken == "" {
		c.Next()
		return
	}

	token, sErr := verifyTokenSignature(c.Request.Context(), accessToken)
	if sErr != nil {
		c.Next()
		return
	}

	jwtClaims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		c.Next()
		return
	}

	if m.rejectGuest(c, jwtClaims) {
		// A guest is anonymous as far as a real-user context goes.
		c.Next()
		return
	}

	claimsData, ok := jwtClaims["data"]
	if !ok {
		c.Next()
		return
	}

	jsonBytes, err := json.Marshal(claimsData)
	if err != nil {
		c.Next()
		return
	}

	var user UserDetails
	if err := json.Unmarshal(jsonBytes, &user); err != nil {
		c.Next()
		return
	}

	clientIP := c.ClientIP()
	verifiedKycStatus, country, err := m.verifyKYCStatus(c.Request.Context(), user.Id, clientIP, user.KycStatus, user.KycCountry)
	if err != nil {
		m.Logger.Error("Error verifying KYC status (optional auth)", zap.String("userId", user.Id), zap.Error(err))
		verifiedKycStatus = user.KycStatus
	}
	user.KycStatus = verifiedKycStatus
	user.KycCountry = country

	ctx := context.WithValue(c.Request.Context(), userContextKey, user)
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}
