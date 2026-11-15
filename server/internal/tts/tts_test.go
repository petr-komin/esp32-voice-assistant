package tts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSynthesizeRequestsDevicePCM(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if r.URL.Path != "/v1/tts" || r.Header.Get("Authorization") != "Bearer k" ||
			json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.Language != "cs" || req.VoiceID != "eve" ||
			req.OutputFormat != (outputFormat{Codec: "pcm", SampleRate: 16000}) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		_, _ = w.Write([]byte{1, 2, 3, 4, 5}) // odd length: last byte dropped
	}))
	defer srv.Close()

	c := &XAI{BaseURL: srv.URL + "/v1", APIKey: "k", Voice: "eve", Language: "cs"}
	pcm, err := c.Synthesize(context.Background(), "Ahoj")
	if err != nil {
		t.Fatal(err)
	}
	if len(pcm) != 4 {
		t.Fatalf("got %d bytes", len(pcm))
	}
}

func TestSynthesizeErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"error":"x"}`))
	}))
	defer srv.Close()
	c := &XAI{BaseURL: srv.URL}
	if _, err := c.Synthesize(context.Background(), "Ahoj"); err == nil {
		t.Error("JSON body accepted as audio")
	}
	if _, err := c.Synthesize(context.Background(), "  "); err == nil {
		t.Error("empty text accepted")
	}
	if _, err := c.Synthesize(context.Background(), strings.Repeat("a", 3000)); err == nil {
		t.Error("long text accepted")
	}
}

func TestWAVHeader(t *testing.T) {
	w := WAV(make([]byte, 10))
	if len(w) != 54 || string(w[0:4]) != "RIFF" || string(w[8:16]) != "WAVEfmt " || string(w[36:40]) != "data" {
		t.Fatalf("bad header % x", w[:44])
	}
}
