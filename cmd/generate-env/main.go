package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// commonRedisServices use the plain "commonRedis" secret (generateSecretsConfig's
// default) - listed explicitly here only because they also gate validity in
// main() below, not because anything picks "redis" for them specifically.
var commonRedisServices = []string{
	"box-service",
	"claw-service",
	"cm-key-service",
	"new-key-service",
	"finops-service",
	"listing-service",
	"prereg-onboarding-service",
	"sales-history-service",
	"saved-items-service",
	"new-kyc-service",
	"go-moment-service",
	"user-behaviour-service",
	"support-platform-service",
	"coupon-service",
	"clan-service",
}

var (
	challengeRedisServices = []string{
		"collectible-service",
		"edition-upgrade-service",
		"fc-select-service",
		"leaderboard-service",
		"locking-service",
		"moment-burn-service",
		"moment-leaderboard-service",
		"new-auth-service",
		"packs-trade-service",
		"scout-service",
	}
	superteamRedisServices = []string{
		"cm-miscellaneous-service",
		"cm-trade-admin-service",
		"cm-trade-service",
		"cm-trade-stats-service",
		"gift-cards-service",
		"iap-admin-service",
		"iap-service",
		"opensea-leaderboard-service",
		"spinner-adminbff-service",
		"spinner-bff-service",
		"superteam-album-admin-service",
		"superteam-album-service",
		"superteam-event-admin-service",
		"superteam-event-service",
		"superteam-ipo-admin-service",
		"superteam-ipo-service",
		"superteam-notification-service",
		"superteam-packs-admin-service",
		"superteam-packs-service",
		"superteam-segmentation-service",
		"superteam-shop-service",
		"superteam-transaction-history-service",
		"superteam-user-service",
		"simulation-service",
		"fantasy-service",
		"contest-service",
		"experience-gateway",
		"fanplay-leaderboard-service",
		"winning-service",
		"referral-service",
		"upgrade-service",
		"mission-service",
		"user-level-service",
		"collectible-score-service",
		"engagement-service",
	}

	// bffServices get the BFF-style env: no mongodb secret, plus APM and
	// RATE_LIMIT. They must also be in one of the redis lists above.
	bffServices = []string{"spinner-bff-service", "spinner-adminbff-service", "experience-gateway"}

	// aerospikeServices gates the aerospikedb SECRETS_CONFIG entry - most
	// services need it not to. Add service names here as they're onboarded.
	aerospikeServices = []string{"superteam-event-admin-service", "superteam-segmentation-service", "superteam-user-service"}

	// postgresServices gates the postgres SECRETS_CONFIG entry and picks
	// which named secret a service reads - they all still land in
	// config.go's shared postgres.* namespace (see item.Env == "postgres"
	// there), same pattern as commonRedis/challengeRedis/superteamRedis
	// above. Add service names here as they're onboarded.
	postgresServices = map[string]postgresSecret{
		"new-auth-service":       postgresAuth,
		"cm-trade-stats-service": postgresSuperteam,
	}
)

type postgresSecret string

const (
	postgresDefault   postgresSecret = "postgres"
	postgresSuperteam postgresSecret = "postgresSuperteam"
	postgresAuth      postgresSecret = "postgresAuth"
)

type configItem struct {
	Key       string `json:"key"`
	Env       string `json:"env"`
	ParseJSON bool   `json:"parseJson,omitempty"`
}

func generateSecretsConfig(serviceName string) []configItem {
	items := []configItem{
		{Key: "secretConfig", Env: "secretConfig", ParseJSON: true},
		{Key: "mongodb", Env: "mongodb", ParseJSON: true},
		{Key: "commonRedis", Env: "redis", ParseJSON: true},
		{Key: "stage", Env: "stage"},
	}

	fmt.Printf("Generating .env for %s service\n", serviceName)

	if slices.Contains(bffServices, serviceName) {
		items = slices.DeleteFunc(items, func(i configItem) bool { return i.Key == "mongodb" })
	}
	if slices.Contains(aerospikeServices, serviceName) {
		items = append(items, configItem{Key: "aerospikedb", Env: "aerospike", ParseJSON: true})
	}
	if pgKey, ok := postgresServices[serviceName]; ok {
		items = append(items, configItem{Key: string(pgKey), Env: "postgres", ParseJSON: true})
	}

	if slices.Contains(challengeRedisServices, serviceName) {
		for i := range items {
			if items[i].Key == "commonRedis" {
				items[i].Key = "challengeRedis"
			}
		}
	}

	if slices.Contains(superteamRedisServices, serviceName) {
		for i := range items {
			if items[i].Key == "commonRedis" {
				items[i].Key = "superteamRedis"
			}
		}
	}
	return items
}

func writeEnvFile(serviceName string, items []configItem) error {
	secretsConfig, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}

	content := fmt.Sprintf(
		"SECRETS_CONFIG='%s'\nENVIRONMENT=dev\nSERVICE_MODE=rest\nIS_LOCAL_DEVELOPMENT=true\nPORT=:8080\nREAD_TIMEOUT=30\nWRITE_TIMEOUT=30\nSERVICE_NAME=%s\nSUBSCRIBERS=[]\nNUM_GOROUTINES=10\nMAX_OUTSTANDING_MESSAGES=1000\nMAX_OUT_STANDING_BYTES=52428800\n",
		secretsConfig, serviceName,
	)

	if slices.Contains(bffServices, serviceName) {
		content += fmt.Sprintf(
			"APM='{\"enabled\": true, \"serviceName\": \"%s\", \"otlpEndpoint\": \"signoz-otel-collector.observability.svc.cluster.local:4317\"}'\nRATE_LIMIT='{\"count\": 250, \"duration\": 60, \"whitelisted-origins\": [\"https://tachyon.rath.fi\"]}'\n",
			serviceName,
		)
	}

	if err := os.WriteFile(".env", []byte(content), 0644); err != nil {
		return err
	}
	fmt.Println("Generated .env file")
	return nil
}

func main() {
	serviceName := ""
	if len(os.Args) >= 2 {
		serviceName = os.Args[1]
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			os.Exit(1)
		}
		serviceName = filepath.Base(cwd)
	}

	valid := slices.Contains(commonRedisServices, serviceName) ||
		slices.Contains(challengeRedisServices, serviceName) ||
		slices.Contains(superteamRedisServices, serviceName)
	if !valid {
		fmt.Fprintf(os.Stderr, "Error: Any redis map doesn't contain serviceName : %s\n", serviceName)
		os.Exit(1)
	}

	items := generateSecretsConfig(serviceName)
	if err := writeEnvFile(serviceName, items); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
