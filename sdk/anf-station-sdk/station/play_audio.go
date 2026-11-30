package station

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

func CmdPlayAudio(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: play-audio <wav_file>")
	}
	wavPath := args[0]

	if _, err := os.Stat(wavPath); err != nil {
		return fmt.Errorf("audio file not found: %s", wavPath)
	}

	audio := NewAndroidAudioOutput("")
	if err := audio.Open(context.Background()); err != nil {
		return fmt.Errorf("android audio not available: %w", err)
	}
	defer audio.Close()

	if err := audio.PlayFile(wavPath); err != nil {
		return fmt.Errorf("play failed: %w", err)
	}

	// Block until killed — caller terminates the process to stop playback
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig

	audio.Stop()
	return nil
}

func CmdStopAudio() error {
	audio := NewAndroidAudioOutput("")
	if err := audio.Open(context.Background()); err != nil {
		return fmt.Errorf("android audio not available: %w", err)
	}
	defer audio.Close()
	return audio.Stop()
}
