package station

import (
	"os"
	"strings"
	"sync"

	anf "anandfactory/sdk"
	"github.com/spf13/viper"
)

var (
	platformOnce   sync.Once
	platformClient *anf.Client
)

// IsPlatformMode returns true when BuildMode was set to "platform" at compile time.
// This is metadata only — use HasCredentials() or Platform() to gate behavior.
func IsPlatformMode() bool {
	return BuildMode == "platform"
}

// HasCredentials returns true when the binary has platform credentials baked in
// (via ldflags, env, or CLI config). This gates upload/encrypt behavior — not BuildMode.
func HasCredentials() bool {
	return Platform() != nil
}

// ValidatePlatformVars is a no-op kept for backward compatibility.
// Credentials are validated lazily when Platform() is called.
func ValidatePlatformVars() {}

func EffectiveBaseURL() string {
	if ANFBaseURL != "" {
		return ANFBaseURL
	}
	return anf.DefaultBaseURL
}


func Platform() *anf.Client {
	platformOnce.Do(func() {
		token := ANFToken
		if token == "" {
			token = loadANFTokenFromCLIConfig()
		}
		if token != "" {
			baseURL := ANFBaseURL
			if baseURL == "" {
				baseURL = viper.GetString("platform.base_url")
			}
			if baseURL == "" {
				baseURL = anf.DefaultBaseURL
			}
			platformClient = anf.New(baseURL, token).
				WithUserAgent("anf-station/" + Version).
				WithRetryPolicy(anf.DefaultRetryPolicy())
		}
	})
	return platformClient
}

func loadANFTokenFromCLIConfig() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	tokenFile := home + "/.config/anandfactory/based-token"
	data, err := os.ReadFile(tokenFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
