package stream_test

import (
	"context"
	"fmt"
	"time"

	"anandfactory/sdk/stream"
)

func Example() {
	ctx := context.Background()

	// Option 1: Static session (testing or external session management)
	provider := stream.StaticSession("wss://media.example.com/stream", "anf_sess_xxx")

	// Option 2: SDK client adapter (auto-renewing sessions)
	// provider := &stream.ClientAdapter{SessionFunc: client.MediaStreamSession}

	conn, err := stream.Dial(ctx, provider, "OMI-G8D722N32RL2", &stream.DialOption{
		UID:     "user-123",
		RelayID: "phone-456",
	})
	if err != nil {
		fmt.Printf("dial: %v\n", err)
		return
	}
	defer conn.Close()

	// Track durable acknowledgments
	conn.Acks().OnDurableAck(func(seq uint64) {
		fmt.Printf("frame %d persisted\n", seq)
	})

	// Send audio frames
	for i := 0; i < 10; i++ {
		seq, err := conn.Send(ctx, &stream.Frame{
			RootAt:     time.Now().UnixMilli(),
			MediaType:  stream.MediaAudio,
			Codec:      stream.CodecOpus,
			SampleRate: 16000,
			Channels:   1,
			DurationMs: 20,
			Data:       []byte("opus-packet"),
		})
		if err != nil {
			fmt.Printf("send: %v\n", err)
			return
		}
		_ = seq
	}

	// Send a video frame
	_, err = conn.Send(ctx, &stream.Frame{
		RootAt:     time.Now().UnixMilli(),
		MediaType:  stream.MediaVideo,
		Codec:      stream.CodecH264,
		SampleRate: 320,
		Channels:   240,
		DurationMs: 33,
		Data:       []byte("h264-nalu"),
	})
	if err != nil {
		fmt.Printf("send video: %v\n", err)
	}
}
