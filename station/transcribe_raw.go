package station

import (
	anf "anandfactory/sdk"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

func transcribeRawSDK(c *anf.Client, ctx context.Context, providerID, programID string, frames [][]byte, opts *anf.TranscribeOptions) (*anf.TranscribeResponse, error) {
	var buf bytes.Buffer
	for _, frame := range frames {
		if err := binary.Write(&buf, binary.LittleEndian, uint32(len(frame))); err != nil {
			return nil, fmt.Errorf("encode frame length: %w", err)
		}
		buf.Write(frame)
	}

	url := c.BaseURL() + "/services/transcribe-raw"
	req, err := http.NewRequestWithContext(ctx, "POST", url, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+c.Token())
	req.Header.Set("X-Codec", "opus")
	req.Header.Set("X-Sample-Rate", "16000")
	req.Header.Set("X-Channels", "1")
	req.Header.Set("X-Frame-Count", strconv.Itoa(len(frames)))
	req.Header.Set("X-Provider-ID", providerID)
	req.Header.Set("X-Program-ID", programID)
	if opts != nil {
		if opts.StationID != "" {
			req.Header.Set("X-Station-ID", opts.StationID)
		}
		if opts.DeviceID != "" {
			req.Header.Set("X-Device-ID", opts.DeviceID)
		}
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("transcribe-raw request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("transcribe-raw HTTP %d: %s", resp.StatusCode, string(body))
	}

	var result anf.TranscribeResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &result, nil
}
