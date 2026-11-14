package anandfactory

import (
	"context"
	"encoding/json"
	"fmt"
)

type TranscribeResult struct {
	Text      string `json:"text"`
	WordCount int    `json:"word_count,omitempty"`
}

func (c *Client) Transcribe(ctx context.Context, providerID, programID, audioPath string) (*TranscribeResult, error) {
	fields := map[string]string{
		"provider_id": providerID,
		"program_id":  programID,
	}
	files := map[string]string{
		"file": audioPath,
	}
	data, err := c.uploadMultipart(ctx, "/ai/transcribe", files, fields)
	if err != nil {
		return nil, fmt.Errorf("transcribe: %w", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("transcribe: invalid response: %w", err)
	}
	text, _ := raw["text"].(string)
	if text == "" {
		if segments, ok := raw["segments"].([]interface{}); ok {
			for _, seg := range segments {
				if m, ok := seg.(map[string]interface{}); ok {
					if t, ok := m["text"].(string); ok {
						text += t + " "
					}
				}
			}
		}
	}
	wc := 0
	if text != "" {
		for _, c := range text {
			if c == ' ' {
				wc++
			}
		}
		wc++
	}
	return &TranscribeResult{Text: text, WordCount: wc}, nil
}
