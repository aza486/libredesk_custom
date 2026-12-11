package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/aiassist"
	"github.com/abhinavxd/libredesk/internal/aifeedback"
	"github.com/knadh/koanf/v2"
)

var optionalWebhookPrefixes = []string{"ai_feedback", "ai_style", "ai_provenance"}

// These tests only load synthetic files and construct clients. They never start
// the app, call a webhook, ping a database or send an HTTP request.
func clearOptionalIntegrationEnvironment(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		for _, prefix := range []string{"LIBREDESK_AI_FEEDBACK__", "LIBREDESK_AI_STYLE__", "LIBREDESK_AI_PROVENANCE__", "LIBREDESK_AI_LEARNING__", "LIBREDESK_AI_TRANSCRIPTION__", "LIBREDESK_FORM_RECIPIENTS__"} {
			if strings.HasPrefix(key, prefix) {
				t.Setenv(key, "") // Restore even an originally present empty variable.
				if err := os.Unsetenv(key); err != nil {
					t.Fatal("could not isolate integration environment")
				}
				break
			}
		}
	}
}

func loadOptionalIntegrationTOML(t *testing.T, content string) *koanf.Koanf {
	t.Helper()
	file := filepath.Join(t.TempDir(), "synthetic.toml")
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal("could not write synthetic configuration")
	}
	k := koanf.New(".")
	if err := k.Set("config", []string{file}); err != nil {
		t.Fatal("could not set synthetic configuration path")
	}
	initConfig(k)
	return k
}

func syntheticOptionalWebhookTOML(prefix string) string {
	endpoint := "http://n8n:5678/webhook/synthetic-" + prefix
	return fmt.Sprintf("[%s]\nendpoint=%q\ntoken=%q\ninternal_http_endpoint=%q\ninternal_http_ip=%q\n", prefix, endpoint, "synthetic-token", endpoint, "172.30.240.5")
}

func optionalWebhookEnabled(k *koanf.Koanf, prefix string) (bool, error) {
	if prefix == "ai_feedback" {
		client, err := aifeedback.NewWithConfig(aifeedback.Config{
			Endpoint: k.String(prefix + ".endpoint"), Token: k.String(prefix + ".token"),
			InternalHTTPEndpoint: k.String(prefix + ".internal_http_endpoint"), InternalHTTPIP: k.String(prefix + ".internal_http_ip"),
		})
		return client != nil, err
	}
	client, err := aiassist.NewWithConfig(aiassist.Config{
		Endpoint: k.String(prefix + ".endpoint"), Token: k.String(prefix + ".token"),
		InternalHTTPEndpoint: k.String(prefix + ".internal_http_endpoint"), InternalHTTPIP: k.String(prefix + ".internal_http_ip"),
	})
	return client != nil, err
}

func TestOptionalIntegrationSampleDefaults(t *testing.T) {
	clearOptionalIntegrationEnvironment(t)
	t.Setenv("TRANSCRIPTION_PROVIDER", "")
	t.Setenv("OPENAI_API_KEY", "")
	k := koanf.New(".")
	if err := k.Set("config", []string{filepath.Join("..", "config.sample.toml")}); err != nil {
		t.Fatal("could not set sample configuration path")
	}
	initConfig(k)
	for _, prefix := range optionalWebhookPrefixes {
		if enabled, err := optionalWebhookEnabled(k, prefix); enabled || err != nil {
			t.Fatalf("sample must leave %s disabled", prefix)
		}
	}
	if client, err := aiassist.NewTranscription(transcriptionConfig(k, nil)); client != nil || err != nil {
		t.Fatal("sample unexpectedly enables transcription")
	}
	previous := ko
	ko = k
	t.Cleanup(func() { ko = previous })
	manager, stopLearning := initLearning(context.Background(), nil)
	defer stopLearning()
	if manager != nil {
		t.Fatal("sample unexpectedly enables Learning")
	}
	if cfg := initFormRecipients(); cfg.DB != nil {
		cfg.DB.Close()
		t.Fatal("sample unexpectedly enables external form database")
	}
}

func TestOptionalIntegrationLegacyAnonymizerPinDoesNotEnableLearning(t *testing.T) {
	clearOptionalIntegrationEnvironment(t)
	t.Setenv("LIBREDESK_AI_LEARNING__ANONYMIZER_INTERNAL_HTTP_IP", "172.30.240.7")
	k := loadOptionalIntegrationTOML(t, "[ai_learning]\ndatabase_dsn=\"\"\ncase_publisher_enabled=false\n")
	previous := ko
	ko = k
	t.Cleanup(func() { ko = previous })
	manager, stopLearning := initLearning(context.Background(), nil)
	defer stopLearning()
	if manager != nil {
		t.Fatal("legacy anonymizer pin unexpectedly enables Learning")
	}
}

func TestOptionalIntegrationIndependentConfigurations(t *testing.T) {
	// All eight combinations cover completely empty, every single integration,
	// pairs and the complete installation, without connecting to any receiver.
	for mask := 0; mask < 1<<len(optionalWebhookPrefixes); mask++ {
		t.Run(fmt.Sprintf("enabled_%03b", mask), func(t *testing.T) {
			clearOptionalIntegrationEnvironment(t)
			var content strings.Builder
			for i, prefix := range optionalWebhookPrefixes {
				if mask&(1<<i) != 0 {
					content.WriteString(syntheticOptionalWebhookTOML(prefix))
				} else {
					fmt.Fprintf(&content, "[%s]\nendpoint=\"\"\ntoken=\"\"\ninternal_http_endpoint=\"\"\ninternal_http_ip=\"\"\n", prefix)
				}
			}
			k := loadOptionalIntegrationTOML(t, content.String())
			for i, prefix := range optionalWebhookPrefixes {
				enabled, err := optionalWebhookEnabled(k, prefix)
				if err != nil || enabled != (mask&(1<<i) != 0) {
					t.Fatalf("independent configuration rejected or unexpectedly enabled %s", prefix)
				}
			}
		})
	}
}

func TestOptionalIntegrationInvalidPartialConfigurations(t *testing.T) {
	for _, prefix := range optionalWebhookPrefixes {
		t.Run(prefix, func(t *testing.T) {
			cases := []struct{ name, field, value string }{
				{"missing_ip", "internal_http_ip", ""},
				{"invalid_ip", "internal_http_ip", "not-an-ip"},
				{"public_ip", "internal_http_ip", "8.8.8.8"},
				{"loopback_ip", "internal_http_ip", "127.0.0.1"},
				{"cidr_instead_of_ip", "internal_http_ip", "172.30.240.0/24"},
				{"missing_token", "token", ""},
				{"missing_endpoint", "endpoint", ""},
				{"missing_exact_grant", "internal_http_endpoint", ""},
				{"different_grant", "internal_http_endpoint", "http://n8n:5678/webhook/other"},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					clearOptionalIntegrationEnvironment(t)
					k := loadOptionalIntegrationTOML(t, syntheticOptionalWebhookTOML(prefix))
					if err := k.Set(prefix+"."+tc.field, tc.value); err != nil {
						t.Fatal("could not set synthetic partial configuration")
					}
					if enabled, err := optionalWebhookEnabled(k, prefix); enabled || err == nil {
						t.Fatal("invalid partial configuration was not rejected")
					}
				})
			}
			t.Run("legacy_ip_only", func(t *testing.T) {
				clearOptionalIntegrationEnvironment(t)
				key := "LIBREDESK_" + strings.ToUpper(prefix) + "__INTERNAL_HTTP_IP"
				t.Setenv(key, "172.30.240.5")
				k := loadOptionalIntegrationTOML(t, "")
				if enabled, err := optionalWebhookEnabled(k, prefix); enabled || err == nil {
					t.Fatal("legacy injected IP must remain an invalid partial configuration")
				}
			})
		})
	}
}

func TestOptionalIntegrationTOMLEnvironmentPrecedence(t *testing.T) {
	for _, prefix := range optionalWebhookPrefixes {
		for _, tc := range []struct {
			name, value string
			set, valid  bool
		}{
			{"unset_preserves_toml", "172.30.240.5", false, true},
			{"explicit_override", "172.30.240.9", true, true},
			{"explicit_empty_overrides_and_fails", "", true, false},
		} {
			t.Run(prefix+"/"+tc.name, func(t *testing.T) {
				clearOptionalIntegrationEnvironment(t)
				if tc.set {
					t.Setenv("LIBREDESK_"+strings.ToUpper(prefix)+"__INTERNAL_HTTP_IP", tc.value)
				}
				k := loadOptionalIntegrationTOML(t, syntheticOptionalWebhookTOML(prefix))
				if k.String(prefix+".internal_http_ip") != tc.value {
					t.Fatal("TOML/environment precedence changed")
				}
				enabled, err := optionalWebhookEnabled(k, prefix)
				if enabled != tc.valid || (err == nil) != tc.valid {
					t.Fatal("effective configuration validation changed")
				}
			})
		}
	}
}

func TestOptionalFormRecipientDatabasePrecedence(t *testing.T) {
	const syntheticDSN = "postgres://synthetic@form-db.invalid/forms?sslmode=disable"
	for _, tc := range []struct {
		name, toml, env string
		set, wantDB     bool
	}{
		{"absent", "", "", false, false},
		{"empty", "database_dsn=\"\"\n", "", false, false},
		{"toml_without_env", "database_dsn=\"" + syntheticDSN + "\"\n", "", false, true},
		{"explicit_env", "", syntheticDSN, true, true},
		{"explicit_empty_disables_toml", "database_dsn=\"" + syntheticDSN + "\"\n", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearOptionalIntegrationEnvironment(t)
			if tc.set {
				t.Setenv("LIBREDESK_FORM_RECIPIENTS__DATABASE_DSN", tc.env)
			}
			k := loadOptionalIntegrationTOML(t, "[form_recipients]\ntechnical_senders=[\"forms@example.test\"]\n"+tc.toml)
			previous := ko
			ko = k
			t.Cleanup(func() { ko = previous })
			cfg := initFormRecipients() // sqlx.Open is lazy; no Ping or query.
			if cfg.DB != nil {
				t.Cleanup(func() { cfg.DB.Close() })
			}
			if (cfg.DB != nil) != tc.wantDB || len(cfg.TechnicalSenders) != 1 || cfg.TechnicalSenders[0] != "forms@example.test" {
				t.Fatal("optional form database or technical sender configuration changed")
			}
		})
	}
}
