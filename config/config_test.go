package config

import "testing"

func TestProductionRuntimeConfig(t *testing.T) {
	t.Setenv("RENDER", "true")
	t.Setenv("GIN_RELEASE", "false")
	t.Setenv("PORT", "8080")
	t.Setenv("DB_PORT", "5432")
	for _, tc := range []struct {
		name, ssl, origins string
		valid              bool
	}{
		{"approved HTTPS origin", "verify-full", "https://instant-wicket-stryker.vercel.app", true},
		{"missing TLS", "disable", "https://instant-wicket-stryker.vercel.app", false},
		{"missing origins", "require", "", false},
		{"wildcard", "require", "https://*.vercel.app", false},
		{"path", "require", "https://instant-wicket-stryker.vercel.app/app", false},
		{"plain HTTP", "require", "http://instant-wicket-stryker.vercel.app", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DB_SSLMODE", tc.ssl)
			t.Setenv("CORS_ORIGINS", tc.origins)
			if err := ValidateRuntime(); (err == nil) != tc.valid {
				t.Fatalf("unexpected runtime validation result: %v", err)
			}
		})
	}
}
