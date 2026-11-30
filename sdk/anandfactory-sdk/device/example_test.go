package device_test

import (
	"context"
	"fmt"

	"anandfactory/sdk/device"
)

func Example() {
	ctx := context.Background()
	baseURL := "https://platform.anandfactory.com"

	// === First boot: activate with serial + code from the box ===
	result, err := device.Activate(ctx, baseURL, "OMI-CV1-ABCD1234", "WXYZ5678")
	if err != nil {
		fmt.Printf("activate: %v\n", err)
		return
	}
	fmt.Printf("activated: %s (product: %s)\n", result.Serial, result.Info.ProductID)

	// Store BOTH persistently:
	// - result.Token: device credential for creating sessions
	// - result.RecoveryKey: backup credential if token is lost (shown ONCE)
	savedToken := result.Token
	_ = result.RecoveryKey // save this securely!
	dev := result.Device

	// === Lost token? Recover with the recovery key ===
	// dev, newToken, err := device.Recover(ctx, baseURL, "OMI-CV1-ABCD1234", savedRecoveryKey)

	// === Subsequent boots: create from stored token ===
	dev = device.New(baseURL, savedToken)

	// === Media streaming (integrates with stream.Dial) ===
	// dev implements stream.SessionProvider, so:
	//   conn, err := stream.Dial(ctx, dev, "OMI-CV1-ABCD1234", nil)
	//   conn.Send(ctx, &stream.Frame{...})

	// === Transcription ===
	// text, err := dev.Transcribe(ctx, "deepgram", "/path/to/audio.wav")

	// === AI invoke ===
	// ai, err := dev.Invoke(ctx, "anthropic", "claude-sonnet-5-5", messages)

	// === Playback ===
	url, err := dev.HLSPlaylistURL(ctx, "OMI-CV1-ABCD1234", 1700000000000, 1700000060000)
	if err == nil {
		fmt.Printf("play: %s\n", url)
	}

	// === Share ===
	// share, err := dev.CreateShare(ctx, "OMI-CV1-ABCD1234", device.ShareOptions{...})

	// === Export ===
	// task, err := dev.ExportCreate(ctx, "OMI-CV1-ABCD1234", fromMs, toMs, "mp3")
	// status, err := dev.ExportStatus(ctx, "OMI-CV1-ABCD1234", task.ID)

	_ = dev
}
