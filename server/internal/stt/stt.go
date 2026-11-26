// Package stt transcribes the device's recordings with the xAI speech-to-text
// API. The device records raw 16-bit little-endian mono PCM at 16 kHz, which
// the API accepts as is, so no conversion or container format is needed.
package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SampleRate is the rate of the PCM passed to Transcribe.
const SampleRate = 16000

const (
	maxAudioSize    = 60 * SampleRate * 2 // the device sends at most 30 s
	maxResponseSize = 1 << 20
	defaultModel    = "grok-voice-transcribe-2.0"
)

// XAI is a client for POST {BaseURL}/stt.
type XAI struct {
	BaseURL  string // e.g. https://api.x.ai/v1
	APIKey   string
	Model    string // default grok-voice-transcribe-2.0
	Language string // e.g. "cs"; empty lets the service detect it
	HTTP     *http.Client
}

// Transcribe returns the text spoken in pcm (16-bit mono at SampleRate).
func (c *XAI) Transcribe(ctx context.Context, pcm []byte) (string, error) {
	if len(pcm) < 2 {
		return "", errors.New("stt: no audio")
	}
	if len(pcm) > maxAudioSize {
		return "", errors.New("stt: audio longer than 60 s")
	}
	model := c.Model
	if model == "" {
		model = defaultModel
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	fields := [][2]string{
		{"model", model},
		{"audio_format", "pcm"},
		{"sample_rate", strconv.Itoa(SampleRate)},
	}
	if c.Language != "" {
		fields = append(fields, [2]string{"language", c.Language})
	}
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			return "", err
		}
	}
	// The API requires the file to be the last part.
	part, err := w.CreateFormFile("file", "audio.pcm")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(pcm[:len(pcm)&^1]); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}

	url := strings.TrimRight(c.BaseURL, "/") + "/stt"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("stt request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return "", fmt.Errorf("stt response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("stt: HTTP %d: %s", resp.StatusCode, snippet(data))
	}
	var out struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.Text == nil {
		return "", fmt.Errorf("stt: unexpected response: %s", snippet(data))
	}
	return strings.TrimSpace(*out.Text), nil
}

func snippet(b []byte) string {
	const max = 300
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}
