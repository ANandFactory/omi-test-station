//go:build cgo

package station

import (
	"fmt"
	"os"

	"gopkg.in/hraban/opus.v2"
)

// DecodeOpusFrames decodes Opus frames to a WAV file (compact mode — no silence padding).
func DecodeOpusFrames(frames [][]byte, outputPath string) (*DecodeResult, error) {
	dec, err := opus.NewDecoder(OpusSampleRate, OpusChannels)
	if err != nil {
		return nil, fmt.Errorf("create opus decoder: %w", err)
	}

	var allPCM []int16
	decoded := 0
	errors := 0

	pcmBuf := make([]int16, OpusFrameSamples)
	for _, frame := range frames {
		n, err := dec.Decode(frame, pcmBuf)
		if err != nil {
			errors++
			continue
		}
		allPCM = append(allPCM, pcmBuf[:n]...)
		decoded++
	}

	if decoded == 0 {
		return &DecodeResult{Decoded: 0, Errors: errors}, nil
	}

	if err := writeWAV(outputPath, allPCM, OpusSampleRate, OpusChannels); err != nil {
		return nil, fmt.Errorf("write WAV: %w", err)
	}

	info, _ := os.Stat(outputPath)
	duration := float64(decoded) * OpusFrameDuration

	return &DecodeResult{
		Decoded:   decoded,
		Errors:    errors,
		DurationS: round2(duration),
		File:      outputPath,
		SizeBytes: info.Size(),
	}, nil
}

// DecodeOpusWalltime decodes Opus frames to a WAV file with silence filling gaps.
func DecodeOpusWalltime(frames [][]byte, timestamps []float64, outputPath string, captureStart, captureEnd float64) (*WalltimeDecodeResult, error) {
	if len(frames) == 0 || len(timestamps) == 0 {
		return &WalltimeDecodeResult{}, nil
	}

	dec, err := opus.NewDecoder(OpusSampleRate, OpusChannels)
	if err != nil {
		return nil, fmt.Errorf("create opus decoder: %w", err)
	}

	firstTS := timestamps[0]
	lastTS := timestamps[len(timestamps)-1]
	if captureStart == 0 {
		captureStart = firstTS
	}
	if captureEnd == 0 {
		captureEnd = lastTS + OpusFrameDuration
	}

	totalDuration := captureEnd - captureStart
	totalSamples := int(totalDuration * OpusSampleRate)
	if totalSamples <= 0 {
		return &WalltimeDecodeResult{}, nil
	}

	pcmBuffer := make([]int16, totalSamples)
	decoded := 0
	errors := 0
	var gaps []GapDetail
	prevEndS := 0.0

	pcmBuf := make([]int16, OpusFrameSamples)
	for i, frame := range frames {
		ts := timestamps[i]
		offsetS := ts - captureStart
		sampleOffset := int(offsetS * OpusSampleRate)

		// Detect gaps
		if i == 0 && offsetS > OpusFrameDuration*1.5 {
			gaps = append(gaps, GapDetail{StartS: 0, EndS: round2(offsetS), DurationS: round2(offsetS)})
		} else if i > 0 {
			gap := offsetS - prevEndS
			if gap > OpusFrameDuration*1.5 {
				gaps = append(gaps, GapDetail{
					StartS:    round2(prevEndS),
					EndS:      round2(offsetS),
					DurationS: round2(gap),
				})
			}
		}

		n, err := dec.Decode(frame, pcmBuf)
		if err != nil {
			errors++
			prevEndS = offsetS + OpusFrameDuration
			continue
		}

		endOffset := sampleOffset + n
		if endOffset > totalSamples {
			endOffset = totalSamples
		}
		if sampleOffset >= 0 && sampleOffset < totalSamples {
			copy(pcmBuffer[sampleOffset:endOffset], pcmBuf[:endOffset-sampleOffset])
		}

		decoded++
		frameEndS := offsetS + OpusFrameDuration
		prevEndS = frameEndS
	}

	// Trailing silence
	if prevEndS < totalDuration-OpusFrameDuration {
		gaps = append(gaps, GapDetail{
			StartS:    round2(prevEndS),
			EndS:      round2(totalDuration),
			DurationS: round2(totalDuration - prevEndS),
		})
	}

	if err := writeWAV(outputPath, pcmBuffer, OpusSampleRate, OpusChannels); err != nil {
		return nil, fmt.Errorf("write WAV: %w", err)
	}

	info, _ := os.Stat(outputPath)
	audioS := float64(decoded) * OpusFrameDuration
	silenceS := totalDuration - audioS
	var audioPct float64
	if totalDuration > 0 {
		audioPct = round1(audioS / totalDuration * 100)
	}

	return &WalltimeDecodeResult{
		Decoded:    decoded,
		Errors:     errors,
		DurationS:  round2(totalDuration),
		AudioS:     round2(audioS),
		SilenceS:   round2(silenceS),
		AudioPct:   audioPct,
		Gaps:       len(gaps),
		GapDetails: gaps,
		File:       outputPath,
		SizeBytes:  info.Size(),
	}, nil
}

