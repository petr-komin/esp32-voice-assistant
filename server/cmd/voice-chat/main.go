// Command voice-chat is a text console for the voice agent: type what you
// would say to the device and read what it would say back. It uses the same
// agent, model and tools as the voice server, without audio.
//
//	voice-chat              interactive; /reset forgets the conversation, /quit exits
//	voice-chat -q "text"    one question, answer on stdout
//	voice-chat -speak       also synthesize the answer (xAI TTS) and play it
//	voice-chat -save DIR    also save each spoken answer as WAV
//
// Configuration comes from the environment (see secrets/server.env.example).
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata" // Europe/Prague in minimal images

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/tools"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/tts"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	question := flag.String("q", "", "ask one question and exit")
	toolsDir := flag.String("tools", envOr("TOOLS_DIR", "tools"), "directory with tool manifests")
	verbose := flag.Bool("v", false, "log tool calls to stderr")
	speak := flag.Bool("speak", false, "synthesize the answer and play it")
	player := flag.String("play", envOr("TTS_PLAYER", "pacat --playback --raw --format=s16le --rate=16000 --channels=1"),
		"command that plays 16 kHz 16-bit mono PCM from stdin")
	saveDir := flag.String("save", "", "save each spoken answer as WAV into this directory")
	flag.Parse()

	key := os.Getenv("LLM_API_KEY")
	model := os.Getenv("LLM_MODEL")
	if key == "" || model == "" {
		return errors.New("LLM_API_KEY and LLM_MODEL must be set (secrets/server.env)")
	}
	reg, err := tools.Load(*toolsDir)
	if err != nil {
		return fmt.Errorf("tools: %w", err)
	}
	loc, err := time.LoadLocation(envOr("TZ", "Europe/Prague"))
	if err != nil {
		return err
	}
	level := slog.LevelWarn
	if *verbose {
		level = slog.LevelInfo
	}
	a := &agent.Agent{
		LLM: &llm.OpenAI{
			BaseURL:   envOr("LLM_BASE_URL", "https://api.x.ai/v1"),
			APIKey:    key,
			Model:     model,
			MaxTokens: 400,
		},
		Tools:    reg,
		Location: loc,
		Log:      slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})),
	}

	var voice *speaker
	if *speak || *saveDir != "" {
		voice = &speaker{
			tts: &tts.XAI{
				BaseURL:  envOr("TTS_BASE_URL", envOr("LLM_BASE_URL", "https://api.x.ai/v1")),
				APIKey:   envOr("TTS_API_KEY", key),
				Voice:    envOr("TTS_VOICE", "ara"),
				Language: envOr("TTS_LANGUAGE", "cs"),
			},
			saveDir: *saveDir,
		}
		if *speak {
			voice.player = strings.Fields(*player)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var conv agent.Conversation

	if *question != "" {
		answer, err := ask(ctx, a, &conv, *question)
		if err != nil {
			return err
		}
		fmt.Println(answer)
		return voice.say(ctx, answer)
	}

	fmt.Fprintf(os.Stderr, "model %s, tools: %s\n/reset forgets the conversation, /quit exits\n",
		model, strings.Join(reg.Names(), ", "))
	if sk := reg.Skipped(); len(sk) > 0 {
		fmt.Fprintf(os.Stderr, "not configured: %s\n", strings.Join(sk, ", "))
	}
	in := bufio.NewScanner(os.Stdin)
	for {
		fmt.Fprint(os.Stderr, "> ")
		if !in.Scan() {
			fmt.Fprintln(os.Stderr)
			return in.Err()
		}
		line := strings.TrimSpace(in.Text())
		switch line {
		case "":
			continue
		case "/quit", "/exit":
			return nil
		case "/reset":
			conv.Reset()
			fmt.Fprintln(os.Stderr, "(conversation cleared)")
			continue
		}
		start := time.Now()
		answer, err := ask(ctx, a, &conv, line)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			fmt.Fprintln(os.Stderr, "error:", err)
			continue
		}
		fmt.Println(answer)
		fmt.Fprintf(os.Stderr, "(%.1f s)\n", time.Since(start).Seconds())
		if err := voice.say(ctx, answer); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
}

// speaker turns answers into sound: plays them and/or saves them as WAV.
type speaker struct {
	tts     *tts.XAI
	player  []string // nil: do not play
	saveDir string   // "": do not save
	count   int
}

func (s *speaker) say(ctx context.Context, text string) error {
	if s == nil {
		return nil
	}
	start := time.Now()
	pcm, err := s.tts.Synthesize(ctx, text)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "(tts %.1f s, %.1f s of audio)\n",
		time.Since(start).Seconds(), float64(len(pcm))/(2*tts.SampleRate))

	if s.saveDir != "" {
		s.count++
		name := filepath.Join(s.saveDir, fmt.Sprintf("answer-%s-%02d.wav", time.Now().Format("150405"), s.count))
		if err := os.WriteFile(name, tts.WAV(pcm), 0o644); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "(saved", name+")")
	}
	if len(s.player) > 0 {
		cmd := exec.CommandContext(ctx, s.player[0], s.player[1:]...)
		cmd.Stdin = strings.NewReader(string(pcm))
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("player %s: %w", s.player[0], err)
		}
	}
	return nil
}

func ask(ctx context.Context, a *agent.Agent, conv *agent.Conversation, text string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	return a.Ask(ctx, conv, text)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
