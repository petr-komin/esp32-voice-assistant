// Package tts converts the agent's answer to speech with the xAI text-to-speech
// API. The output is raw 16-bit little-endian mono PCM at the device's sample
// rate, so it can be streamed to the device without conversion.
package tts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// SampleRate is the rate of the returned PCM (the device plays 16 kHz).
const SampleRate = 16000

const (
	maxTextRunes = 2000                // answers are a few sentences; refuse runaway text
	maxAudioSize = 60 * SampleRate * 2 // 60 s of audio
)

// XAI is a client for POST {BaseURL}/tts.
type XAI struct {
	BaseURL  string // e.g. https://api.x.ai/v1
	APIKey   string
	Voice    string // e.g. "eve"; GET /v1/tts/voices lists them
	Language string // BCP-47, e.g. "cs"
	HTTP     *http.Client
}

type request struct {
	Text         string       `json:"text"`
	Language     string       `json:"language"`
	VoiceID      string       `json:"voice_id,omitempty"`
	OutputFormat outputFormat `json:"output_format"`
}

type outputFormat struct {
	Codec      string `json:"codec"`
	SampleRate int    `json:"sample_rate"`
}

// Synthesize returns the speech for text as 16-bit mono PCM at SampleRate.
func (c *XAI) Synthesize(ctx context.Context, text string) ([]byte, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("tts: empty text")
	}
	if len([]rune(text)) > maxTextRunes {
		return nil, fmt.Errorf("tts: text longer than %d characters", maxTextRunes)
	}
	lang := c.Language
	if lang == "" {
		lang = "auto"
	}
	body, err := json.Marshal(request{
		Text: text, Language: lang, VoiceID: c.Voice,
		OutputFormat: outputFormat{Codec: "pcm", SampleRate: SampleRate},
	})
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(c.BaseURL, "/") + "/tts"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tts request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAudioSize+1))
	if err != nil {
		return nil, fmt.Errorf("tts response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tts: HTTP %d: %s", resp.StatusCode, snippet(data))
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "audio/") {
		return nil, fmt.Errorf("tts: unexpected content type %q", ct)
	}
	if len(data) > maxAudioSize {
		return nil, errors.New("tts: audio longer than 60 s")
	}
	return data[:len(data)&^1], nil // whole samples only
}

// WAV wraps 16-bit mono PCM in a WAV header, for saving and debugging.
func WAV(pcm []byte) []byte {
	var b bytes.Buffer
	n := uint32(len(pcm))
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+n)
	b.WriteString("WAVEfmt ")
	for _, v := range []any{
		uint32(16), uint16(1), uint16(1), uint32(SampleRate), uint32(SampleRate * 2), uint16(2), uint16(16),
	} {
		_ = binary.Write(&b, binary.LittleEndian, v) // fmt chunk: PCM, mono, 16 bit
	}
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, n)
	b.Write(pcm)
	return b.Bytes()
}

func snippet(b []byte) string {
	const max = 300
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}
