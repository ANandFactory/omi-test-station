package station

import (
	anf "anandfactory/sdk"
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
		return fmt.Errorf("STT provider not configured (set ANF_STT_PROVIDER env var or platform.stt_provider in config.yaml)")
	}

	programID := ANFProgramID
	if programID == "" {
		programID = ProgramIDForPhase("system")
	}
	if programID == "" {
		return fmt.Errorf("program ID not configured (set ANF_PROGRAM_ID or platform.programs.system in config.yaml)")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var opts []anf.TranscribeOption
	if ANFStationUUID != "" {
		opts = append(opts, anf.WithStationID(ANFStationUUID))
	}

	result, err := c.Transcribe(ctx, provider, programID, audioPath, opts...)
	if err != nil {
		return fmt.Errorf("transcription failed: %w", err)
	}

	out, _ := json.Marshal(result)
	fmt.Println(string(out))
	return nil
}
