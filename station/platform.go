package station

import (
	"fmt"
	"os"
	"strings"
	"sync"

	anf "anandfactory/sdk"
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
		"ANF_PUBLIC_KEY":  ANFPublicKey,
		"ANF_PROGRAM_ID":  ANFProgramID,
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
	if v := os.Getenv("ANF_BASE_URL"); v != "" {
		return v
	}
	return anf.DefaultBaseURL
}

func Platform() *anf.Client {
	platformOnce.Do(func() {
		token := ANFToken
		if token == "" {
			token = os.Getenv("ANF_TOKEN")
		}
		if token != "" {
			baseURL := ANFBaseURL
			if baseURL == "" {
				baseURL = os.Getenv("ANF_BASE_URL")
			}
			platformClient = anf.New(baseURL, token).
				WithUserAgent("omi-test-station/" + Version).
				WithRetryPolicy(anf.DefaultRetryPolicy())
		}
	})
	return platformClient
}
