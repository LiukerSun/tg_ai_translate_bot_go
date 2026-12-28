package config

import (
	"strings"
	"testing"
)

func TestLoadAIConfig(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want OpenAIConfig
	}{
		{
			name: "legacy OpenAI key ignores prefilled router fields",
			env: map[string]string{
				"OPENAI_API_KEY": "key-a", "OPENROUTER_API_URL": "https://openrouter.ai/api",
				"OPENROUTER_MODEL": "openai/gpt-4o", "OPENROUTER_X_TITLE": "router",
				"OPENROUTER_HTTP_REFERER": "https://router.example",
			},
			want: OpenAIConfig{Provider: "openai", APIKey: "key-a", APIURL: "https://api.openai.com", Model: "gpt-4o"},
		},
		{
			name: "legacy router key ignores OpenAI fields",
			env: map[string]string{
				"OPENROUTER_API_KEY": "key-r", "OPENAI_API_URL": "https://other.example", "OPENAI_MODEL": "other",
				"OPENROUTER_HTTP_REFERER": "https://example.org", "OPENROUTER_X_TITLE": "bot",
			},
			want: OpenAIConfig{Provider: "openrouter", APIKey: "key-r", APIURL: "https://openrouter.ai/api",
				Model: "openai/gpt-4o", HTTPReferer: "https://example.org", XTitle: "bot"},
		},
		{
			name: "explicit OpenAI selects only its fields",
			env: map[string]string{
				"AI_PROVIDER": " OpenAI ", "OPENAI_API_KEY": " key-a ", "OPENROUTER_API_KEY": "key-r",
				"OPENAI_API_URL": "https://compat.example/v1/", "OPENAI_MODEL": "custom", "OPENROUTER_MODEL": "other",
			},
			want: OpenAIConfig{Provider: "openai", APIKey: "key-a", APIURL: "https://compat.example/v1", Model: "custom"},
		},
		{
			name: "explicit OpenRouter selects only its fields",
			env: map[string]string{
				"AI_PROVIDER": "openrouter", "OPENAI_API_KEY": "key-a", "OPENROUTER_API_KEY": "key-r",
				"OPENROUTER_API_URL": "https://router.example/api", "OPENROUTER_MODEL": "custom",
			},
			want: OpenAIConfig{Provider: "openrouter", APIKey: "key-r", APIURL: "https://router.example/api", Model: "custom"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadAIConfig(func(name string) string { return tt.env[name] })
			if err != nil || got != tt.want {
				t.Fatalf("unexpected provider configuration, error: %v", err)
			}
		})
	}
}

func TestRejectAmbiguousOrInvalidAIConfig(t *testing.T) {
	for _, tt := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"OPENAI_API_KEY": " ", "OPENROUTER_API_KEY": ""}, "OPENAI_API_KEY"},
		{map[string]string{"OPENAI_API_KEY": "secret", "OPENROUTER_API_KEY": "secret"}, "AI_PROVIDER"},
		{map[string]string{"AI_PROVIDER": "secret"}, "AI_PROVIDER"},
		{map[string]string{"AI_PROVIDER": "openrouter", "OPENAI_API_KEY": "secret"}, "OPENROUTER_API_KEY"},
		{map[string]string{"AI_PROVIDER": "openai", "OPENROUTER_API_KEY": "secret"}, "OPENAI_API_KEY"},
		{map[string]string{"OPENAI_API_KEY": "secret", "OPENAI_API_URL": "ftp://example.org"}, "OPENAI_API_URL"},
		{map[string]string{"OPENAI_API_KEY": "secret", "OPENAI_API_URL": "https://secret@example.org"}, "OPENAI_API_URL"},
		{map[string]string{"OPENAI_API_KEY": "secret", "OPENAI_API_URL": "https://example.org?key=secret"}, "OPENAI_API_URL"},
	} {
		_, err := loadAIConfig(func(name string) string { return tt.env[name] })
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "secret") {
			t.Errorf("expected a redacted configuration error identifying %s, got %v", tt.want, err)
		}
	}
}
