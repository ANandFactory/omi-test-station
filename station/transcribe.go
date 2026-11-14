package station

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

func CmdTranscribe(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: transcribe <audio_file>")
	}
	audioPath := args[0]

	if _, err := os.Stat(audioPath); err != nil {
		return fmt.Errorf("audio file not found: %s", audioPath)
	}

	c := Platform()
	if c == nil {
		return fmt.Errorf("platform client not available (set ANF_TOKEN env var or build with platform mode)")
	}

	provider := ANFSTTProvider
	if provider == "" {
		provider = os.Getenv("ANF_STT_PROVIDER")
	}
	if provider == "" {
		return fmt.Errorf("STT provider not configured (set ANF_STT_PROVIDER or build with stt_provider in versions.json)")
	}

	programID := ANFProgramID
	if programID == "" {
		programID = os.Getenv("ANF_PROGRAM_ID")
	}
	if programID == "" {
		return fmt.Errorf("program ID not configured (set ANF_PROGRAM_ID or build with platform mode)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	result, err := c.Transcribe(ctx, provider, programID, audioPath)
	if err != nil {
		return fmt.Errorf("transcription failed: %w", err)
	}

	out, _ := json.Marshal(result)
	fmt.Println(string(out))
	return nil
}
