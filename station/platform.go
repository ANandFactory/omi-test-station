package station

import (
	"fmt"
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

func IsPlatformMode() bool {
	return BuildMode == "platform"
}

// ValidatePlatformVars checks that all required ANF_ vars are set in platform mode.
// Call at startup before any platform operations. Exits with error if any are missing.
func ValidatePlatformVars() {
	if !IsPlatformMode() {
		return
	}
	required := map[string]string{
		"ANF_TOKEN":      ANFToken,
		"ANF_PUBLIC_KEY": ANFPublicKey,
		"ANF_PROGRAM_ID": ANFProgramID,
	}
	var missing []string
	for name, val := range required {
		if val == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(os.Stderr, "FATAL: platform mode requires these vars (got empty): %s\n", strings.Join(missing, ", "))
		os.Exit(1)
	}
}

func EffectiveBaseURL() string {
	if ANFBaseURL != "" {
		return ANFBaseURL
	}
	return anf.DefaultBaseURL
}

// ProgramIDForPhase returns the program ID for a specific phase (e.g. "provision", "fct").
// It checks config.yaml platform.programs.<phase> first, then falls back to the global ANFProgramID.
func ProgramIDForPhase(phase string) string {
	if id := viper.GetString("platform.programs." + phase); id != "" {
		return id
	}
	return ANFProgramID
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
				WithUserAgent("omi-test-station/" + Version).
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
