package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	sdk "anf-station-sdk/station"
	_ "omi-test-station/omi"

	anf "anandfactory/sdk"
)

const wavRelPath = "sdk/anf-station-sdk/station/embed/audio/conv_speech_10s.wav"

func main() {
	wavData, err := os.ReadFile(wavRelPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Cannot read WAV: %v\n", err)
		os.Exit(1)
	}

	hash := fmt.Sprintf("%x", sha256.Sum256(wavData))
	fmt.Printf("  WAV:  %s (%d KB)\n", wavRelPath, len(wavData)/1024)
	fmt.Printf("  Hash: %s\n", hash)

	c := sdk.Platform()
	if c == nil {
		fmt.Fprintf(os.Stderr, "Platform client not available — set ANF env vars (make dev-env PROGRAM=mfg)\n")
		os.Exit(1)
	}

	provider := sdk.ANFSTTProvider
	programID := sdk.ANFProgramID
	if provider == "" || programID == "" {
		fmt.Fprintf(os.Stderr, "STT provider or program ID not configured\n")
		os.Exit(1)
	}

	fmt.Printf("  Transcribing via platform API...\n")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var opts *anf.TranscribeOptions
	if sdk.ANFStationUUID != "" {
		opts = &anf.TranscribeOptions{StationID: sdk.ANFStationUUID}
	}

	result, err := c.Transcribe(ctx, provider, programID, wavRelPath, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Transcription failed: %v\n", err)
		os.Exit(1)
	}

	text := strings.TrimSpace(result.Text)
	if text == "" {
		fmt.Fprintf(os.Stderr, "Transcription returned empty text\n")
		os.Exit(1)
	}

	ref := struct {
		Hash string `json:"hash"`
		Text string `json:"text"`
	}{Hash: hash, Text: text}

	refPath := wavRelPath + ".ref.json"
	data, _ := json.Marshal(ref)
	if err := os.WriteFile(refPath, data, 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Cannot write ref JSON: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("  Text:  %q\n", text)
	fmt.Printf("  Words: %d\n", len(strings.Fields(text)))
	fmt.Printf("  Saved: %s\n", refPath)
}
