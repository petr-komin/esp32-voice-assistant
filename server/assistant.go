package main

import (
	"context"
	"log/slog"
	"sync"
	"time"
	"unicode"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
)

// The device gives up 15 s after "end" (docs/protocol.md); answer or fail
// before that, so it shows a proper error instead of a timeout.
const replyTimeout = 13 * time.Second

// The device waits 10 s for the goodbye and then sleeps silently.
const goodbyeTimeout = 8 * time.Second

// goodbyePrompt asks for a short farewell. It goes to a fresh conversation, so
// it neither sees nor pollutes what the user talked about.
const goodbyePrompt = "[Systémová zpráva, ne od uživatele: krabička teď usne, protože s ní " +
	"chvíli nikdo nemluvil. Rozluč se jednou krátkou větou, nejvýš deseti slovy, " +
	"pokaždé trochu jinak. Nepoužívej nástroje a na nic se neptej.]"

const (
	minSpeechBytes = sampleRate / 4 * 2 // 250 ms; shorter is a click, not speech
	maxDevices     = 16                 // conversations kept in memory
	notUnderstood  = "Promiň, tomu jsem nerozuměla. Zkus to prosím ještě jednou."
)

type transcriber interface {
	Transcribe(ctx context.Context, pcm []byte) (string, error)
}

type synthesizer interface {
	Synthesize(ctx context.Context, text string) ([]byte, error)
}

type asker interface {
	Ask(ctx context.Context, conv *agent.Conversation, text string) (string, error)
}

// assistant turns a recorded utterance into a spoken answer:
// speech-to-text, the agent (model and tools), text-to-speech.
type assistant struct {
	stt   transcriber
	agent asker
	tts   synthesizer

	mu      sync.Mutex
	devices map[string]*device
}

// device is the conversation of one box. The lock keeps two connections with
// the same device id from interleaving their turns.
type device struct {
	mu   sync.Mutex
	conv agent.Conversation
}

// reply returns the PCM answer to audio, or a *protocolError whose code tells
// the device which stage failed.
func (a *assistant) reply(ctx context.Context, id string, audio []byte, bat battery, log *slog.Logger) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, replyTimeout)
	defer cancel()

	text := ""
	if len(audio) >= minSpeechBytes {
		start := time.Now()
		var err error
		text, err = a.stt.Transcribe(ctx, audio)
		if err != nil {
			return nil, "", &protocolError{"stt_failed", err.Error()}
		}
		log.Info("heard", "text", text, "ms", time.Since(start).Milliseconds())
	}

	// Noise, a cough or a slammed door: do not spend a model call on it.
	answer, action := notUnderstood, "not_understood"
	if hasWords(text) {
		start := time.Now()
		dev := a.device(id)
		dev.mu.Lock()
		dev.conv.SetStatus(bat.status())
		sleep := false
		var err error
		answer, err = a.agent.Ask(withSleepRequest(ctx, &sleep), &dev.conv, text)
		dev.mu.Unlock()
		if err != nil {
			return nil, "", &protocolError{"llm_failed", err.Error()}
		}
		action = "answer"
		if sleep {
			action = "sleep" // the device sleeps once it has played the answer
		}
		log.Info("answer", "text", answer, "ms", time.Since(start).Milliseconds())
	}

	start := time.Now()
	pcm, err := a.tts.Synthesize(ctx, answer)
	if err != nil {
		return nil, "", &protocolError{"tts_failed", err.Error()}
	}
	log.Info("speech synthesized", "seconds", float64(len(pcm))/2/sampleRate, "ms", time.Since(start).Milliseconds())
	return pcm, action, nil
}

// goodbye returns a short spoken farewell, worded by the model each time.
func (a *assistant) goodbye(ctx context.Context, log *slog.Logger) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, goodbyeTimeout)
	defer cancel()

	start := time.Now()
	var conv agent.Conversation
	text, err := a.agent.Ask(ctx, &conv, goodbyePrompt)
	if err != nil {
		return nil, &protocolError{"llm_failed", err.Error()}
	}
	log.Info("goodbye", "text", text, "ms", time.Since(start).Milliseconds())
	pcm, err := a.tts.Synthesize(ctx, text)
	if err != nil {
		return nil, &protocolError{"tts_failed", err.Error()}
	}
	return pcm, nil
}

// batteryWarning returns a spoken request to charge a nearly empty battery.
func (a *assistant) batteryWarning(ctx context.Context, bat battery, log *slog.Logger) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, goodbyeTimeout)
	defer cancel()

	var conv agent.Conversation
	conv.SetStatus(bat.status())
	text, err := a.agent.Ask(ctx, &conv, batteryWarningPrompt(bat))
	if err != nil {
		return nil, err
	}
	log.Info("battery warning", "text", text)
	return a.tts.Synthesize(ctx, text)
}

// device returns the conversation of a box. Beyond maxDevices ids a box gets a
// conversation that is not remembered, so a stream of made-up ids from a
// leaked token cannot grow memory without bound.
func (a *assistant) device(id string) *device {
	a.mu.Lock()
	defer a.mu.Unlock()
	if d, ok := a.devices[id]; ok {
		return d
	}
	d := &device{}
	if a.devices == nil {
		a.devices = map[string]*device{}
	}
	if len(a.devices) < maxDevices {
		a.devices[id] = d
	}
	return d
}

// hasWords reports whether a transcript holds at least two letters; the
// service returns "" or stray punctuation for noise.
func hasWords(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			if n++; n >= 2 {
				return true
			}
		}
	}
	return false
}
