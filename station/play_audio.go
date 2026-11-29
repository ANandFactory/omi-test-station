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

	host := NewAndroidBLEHost("")
	if err := host.Open(context.Background()); err != nil {
		return fmt.Errorf("companion app not available: %w", err)
	}
	defer host.Close()

	audio := NewAndroidAudioOutput("", host)
	if err := audio.Open(context.Background()); err != nil {
		return fmt.Errorf("android audio not available: %w", err)
	}
	defer audio.Close()

	if err := audio.PlayFile(wavPath); err != nil {
		return fmt.Errorf("play failed: %w", err)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig

	audio.Stop()
	return nil
}

func CmdStopAudio() error {
	host := NewAndroidBLEHost("")
	if err := host.Open(context.Background()); err != nil {
		return fmt.Errorf("companion app not available: %w", err)
	}
	defer host.Close()

	return host.client.AudioStop()
}
