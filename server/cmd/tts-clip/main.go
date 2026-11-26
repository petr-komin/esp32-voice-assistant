// Command tts-clip synthesizes a fixed phrase with the server's voice and
// saves it as raw 16 kHz 16-bit mono PCM, for clips built into the firmware
// (e.g. the empty-battery message, which plays without Wi-Fi).
//
//	tts-clip -out ../firmware/main/clips/battery_empty.pcm "Baterie je vybitá."
//
// It reads LLM_API_KEY, LLM_BASE_URL, TTS_VOICE and TTS_LANGUAGE like the
// server (secrets/server.env).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/tts"
)

func main() {
	out := flag.String("out", "", "output file (raw PCM)")
	flag.Parse()
	text := strings.Join(flag.Args(), " ")
	if *out == "" || text == "" {
		fmt.Fprintln(os.Stderr, "usage: tts-clip -out FILE.pcm TEXT")
		os.Exit(2)
	}
	if err := run(*out, text); err != nil {
		fmt.Fprintln(os.Stderr, "tts-clip:", err)
		os.Exit(1)
	}
}

func run(out, text string) error {
	key := os.Getenv("LLM_API_KEY")
	if key == "" {
		return fmt.Errorf("LLM_API_KEY is not set")
	}
	client := &tts.XAI{
		BaseURL:  envOr("TTS_BASE_URL", envOr("LLM_BASE_URL", "https://api.x.ai/v1")),
		APIKey:   envOr("TTS_API_KEY", key),
		Voice:    envOr("TTS_VOICE", "ara"),
		Language: envOr("TTS_LANGUAGE", "cs"),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pcm, err := client.Synthesize(ctx, text)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, pcm, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %.1f s, %d bytes\n", out, float64(len(pcm))/2/tts.SampleRate, len(pcm))
	return nil
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}
