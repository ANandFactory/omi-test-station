package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	_ "anf-station-sdk/nrf"
	sdk "anf-station-sdk/station"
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

	fmt.Printf("  Transcribing via platform API...\n")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	result, err := sdk.Transcribe(ctx, wavRelPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Transcription failed: %v\n", err)
		os.Exit(1)
	}
	if result == nil {
		fmt.Fprintf(os.Stderr, "Transcription returned nil\n")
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
