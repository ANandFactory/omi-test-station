package station

import (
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

func Platform() *anf.Client {
	platformOnce.Do(func() {
		if ANFBaseURL != "" && ANFToken != "" {
			platformClient = anf.New(ANFBaseURL, ANFToken).
				WithUserAgent("omi-test-station/" + Version).
				WithRetryPolicy(anf.DefaultRetryPolicy())
		}
	})
	return platformClient
}
