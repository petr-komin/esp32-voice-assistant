package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
)

func dial(t *testing.T) (context.Context, *websocket.Conn) {
	t.Helper()
	s := &server{token: "0123456789abcdef", log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return ctx, c
}

func send(t *testing.T, ctx context.Context, c *websocket.Conn, msg message) {
	t.Helper()
	if err := writeJSON(ctx, c, msg); err != nil {
		t.Fatal(err)
	}
}

func expect(t *testing.T, ctx context.Context, c *websocket.Conn, want string) message {
	t.Helper()
	typ, data, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("expected %q: %v", want, err)
	}
	var msg message
	if typ != websocket.MessageText || json.Unmarshal(data, &msg) != nil || msg.Type != want {
		t.Fatalf("expected %q, got %s", want, data)
	}
	return msg
}

func TestEcho(t *testing.T) {
	ctx, c := dial(t)
	send(t, ctx, c, message{Type: "hello", Device: "test", Token: "0123456789abcdef", FW: "0.1"})
	expect(t, ctx, c, "ready")

	// Two rounds in a row: the buffer must be emptied between them.
	for round := 0; round < 2; round++ {
		send(t, ctx, c, message{Type: "start", Format: "pcm16", Rate: 16000})
		expect(t, ctx, c, "ack")

		audio := make([]byte, 3*frameBytes+123)
		for i := range audio {
			audio[i] = byte(i*7 + round)
		}
		for start := 0; start < len(audio); start += 1000 {
			end := min(start+1000, len(audio))
			if err := c.Write(ctx, websocket.MessageBinary, audio[start:end]); err != nil {
				t.Fatal(err)
			}
		}
		send(t, ctx, c, message{Type: "end"})
		expect(t, ctx, c, "thinking")
		expect(t, ctx, c, "audio_start")

		var got []byte
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if typ == websocket.MessageText {
				var msg message
				json.Unmarshal(data, &msg)
				if msg.Type != "done" {
					t.Fatalf("expected done, got %s", data)
				}
				break
			}
			got = append(got, data...)
		}
		if !bytes.Equal(got, audio) {
			t.Fatalf("round %d: echoed audio differs (%d B instead of %d B)", round, len(got), len(audio))
		}
	}
}

func TestBadToken(t *testing.T) {
	ctx, c := dial(t)
	send(t, ctx, c, message{Type: "hello", Device: "test", Token: "wrong-token-wrong"})
	if msg := expect(t, ctx, c, "error"); msg.Code != "auth" {
		t.Fatalf("expected code auth, got %q", msg.Code)
	}
}

func TestWrongFormat(t *testing.T) {
	ctx, c := dial(t)
	send(t, ctx, c, message{Type: "hello", Device: "test", Token: "0123456789abcdef"})
	expect(t, ctx, c, "ready")
	send(t, ctx, c, message{Type: "start", Format: "pcm16", Rate: 44100})
	if msg := expect(t, ctx, c, "error"); msg.Code != "format" {
		t.Fatalf("expected code format, got %q", msg.Code)
	}
}

func TestWAVHeader(t *testing.T) {
	w := wav(make([]byte, 320))
	if len(w) != 364 || string(w[0:4]) != "RIFF" || string(w[36:40]) != "data" {
		t.Fatalf("bad header: % x", w[:44])
	}
}

type fakeSTT struct{ text string }

func (f fakeSTT) Transcribe(context.Context, []byte) (string, error) { return f.text, nil }

type fakeTTS struct{}

// Synthesize returns one byte per character, so tests can tell answers apart.
func (fakeTTS) Synthesize(_ context.Context, text string) ([]byte, error) {
	return []byte(strings.Repeat("x", len(text)+len(text)%2)), nil
}

type fakeAgent struct {
	asked []string
	err   error
}

func (f *fakeAgent) Ask(_ context.Context, conv *agent.Conversation, text string) (string, error) {
	f.asked = append(f.asked, text)
	return "Venku je dvanáct stupňů.", f.err
}

func dialAssistant(t *testing.T, a *assistant) (context.Context, *websocket.Conn) {
	t.Helper()
	ctx, c := dialAssistantNoHello(t, a)
	send(t, ctx, c, message{Type: "hello", Device: "chatka-box", Token: "0123456789abcdef"})
	expect(t, ctx, c, "ready")
	return ctx, c
}

func dialAssistantNoHello(t *testing.T, a *assistant) (context.Context, *websocket.Conn) {
	t.Helper()
	s := &server{token: "0123456789abcdef", assistant: a, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return ctx, c
}

// utterance sends one recording and returns the reply audio and the done message.
func utterance(t *testing.T, ctx context.Context, c *websocket.Conn, audio []byte) ([]byte, message) {
	t.Helper()
	send(t, ctx, c, message{Type: "start", Format: "pcm16", Rate: 16000})
	expect(t, ctx, c, "ack")
	if err := c.Write(ctx, websocket.MessageBinary, audio); err != nil {
		t.Fatal(err)
	}
	send(t, ctx, c, message{Type: "end"})
	expect(t, ctx, c, "thinking")
	expect(t, ctx, c, "audio_start")
	var got []byte
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ == websocket.MessageText {
			var msg message
			if json.Unmarshal(data, &msg) != nil || msg.Type != "done" {
				t.Fatalf("expected done, got %s", data)
			}
			return got, msg
		}
		got = append(got, data...)
	}
}

func TestAssistantAnswers(t *testing.T) {
	ag := &fakeAgent{}
	ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{"Jak je venku?"}, agent: ag, tts: fakeTTS{}})
	got, done := utterance(t, ctx, c, make([]byte, sampleRate))
	if len(ag.asked) != 1 || ag.asked[0] != "Jak je venku?" {
		t.Fatalf("agent asked %q", ag.asked)
	}
	if want := len("Venku je dvanáct stupňů."); len(got) != want+want%2 || done.Action["name"] != "answer" {
		t.Fatalf("reply %d B, action %v", len(got), done.Action)
	}
}

func TestAssistantSkipsNoise(t *testing.T) {
	for name, tc := range map[string]struct {
		text  string
		audio int
	}{
		"empty transcript": {"", sampleRate},
		"punctuation only": {" . ", sampleRate},
		"too short":        {"Ahoj", 100},
	} {
		t.Run(name, func(t *testing.T) {
			ag := &fakeAgent{}
			ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{tc.text}, agent: ag, tts: fakeTTS{}})
			_, done := utterance(t, ctx, c, make([]byte, tc.audio))
			if len(ag.asked) != 0 || done.Action["name"] != "not_understood" {
				t.Fatalf("agent asked %q, action %v", ag.asked, done.Action)
			}
		})
	}
}

func TestAssistantReportsFailedStage(t *testing.T) {
	ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{"Ahoj"}, agent: &fakeAgent{err: errors.New("down")}, tts: fakeTTS{}})
	send(t, ctx, c, message{Type: "start", Format: "pcm16", Rate: 16000})
	expect(t, ctx, c, "ack")
	if err := c.Write(ctx, websocket.MessageBinary, make([]byte, sampleRate)); err != nil {
		t.Fatal(err)
	}
	send(t, ctx, c, message{Type: "end"})
	expect(t, ctx, c, "thinking")
	if msg := expect(t, ctx, c, "error"); msg.Code != "llm_failed" {
		t.Fatalf("expected llm_failed, got %q", msg.Code)
	}
}

func TestInvalidDeviceID(t *testing.T) {
	ctx, c := dial(t)
	send(t, ctx, c, message{Type: "hello", Device: "../../etc", Token: "0123456789abcdef"})
	if msg := expect(t, ctx, c, "error"); msg.Code != "protocol" {
		t.Fatalf("expected code protocol, got %q", msg.Code)
	}
}

func TestDeviceConversationsAreBounded(t *testing.T) {
	a := &assistant{}
	if a.device("a") != a.device("a") {
		t.Fatal("same id must share a conversation")
	}
	for i := 0; i < 2*maxDevices; i++ {
		a.device(fmt.Sprint("dev", i))
	}
	if len(a.devices) != maxDevices {
		t.Fatalf("%d conversations kept", len(a.devices))
	}
}

type recordingSTT struct{ got chan []byte }

func (r recordingSTT) Transcribe(_ context.Context, pcm []byte) (string, error) {
	r.got <- pcm
	return "ahoj", nil
}

func TestEchoTranscribes(t *testing.T) {
	rec := recordingSTT{got: make(chan []byte, 1)}
	s := &server{token: "0123456789abcdef", echoSTT: rec, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ts := httptest.NewServer(s.mux())
	t.Cleanup(ts.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	send(t, ctx, c, message{Type: "hello", Device: "chatka-box", Token: "0123456789abcdef"})
	expect(t, ctx, c, "ready")

	audio := bytes.Repeat([]byte{1, 2}, 4000)
	got, done := utterance(t, ctx, c, audio)
	if !bytes.Equal(got, audio) || done.Action["name"] != "echo" {
		t.Fatalf("echo changed: %d B, %v", len(got), done.Action)
	}
	select {
	case pcm := <-rec.got:
		if !bytes.Equal(pcm, audio) {
			t.Fatal("transcribed audio differs")
		}
	case <-ctx.Done():
		t.Fatal("not transcribed")
	}
}

// readReply reads audio frames up to "done" after an "audio_start".
func readReply(t *testing.T, ctx context.Context, c *websocket.Conn) ([]byte, message) {
	t.Helper()
	var got []byte
	for {
		typ, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if typ == websocket.MessageText {
			var msg message
			if json.Unmarshal(data, &msg) != nil || msg.Type != "done" {
				t.Fatalf("expected done, got %s", data)
			}
			return got, msg
		}
		got = append(got, data...)
	}
}

func TestGoodbyeIsSpokenAndKeepsConnection(t *testing.T) {
	ag := &fakeAgent{}
	ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{"Ahoj"}, agent: ag, tts: fakeTTS{}})
	send(t, ctx, c, message{Type: "sleep"})
	expect(t, ctx, c, "audio_start")
	got, done := readReply(t, ctx, c)
	if len(got) == 0 || done.Action["name"] != "goodbye" {
		t.Fatalf("goodbye %d B, action %v", len(got), done.Action)
	}
	if len(ag.asked) != 1 || ag.asked[0] != goodbyePrompt {
		t.Fatalf("agent asked %q", ag.asked)
	}
	// The device may still talk (or close) after the goodbye.
	if _, done := utterance(t, ctx, c, make([]byte, sampleRate)); done.Action["name"] != "answer" {
		t.Fatalf("after goodbye: %v", done.Action)
	}
}

func TestGoodbyeFailureReportsError(t *testing.T) {
	ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{"Ahoj"}, agent: &fakeAgent{err: errors.New("offline")}, tts: fakeTTS{}})
	send(t, ctx, c, message{Type: "sleep"})
	if msg := expect(t, ctx, c, "error"); msg.Code != "llm_failed" {
		t.Fatalf("expected llm_failed, got %q", msg.Code)
	}
}

func TestGoodbyeInEchoModeIsSilent(t *testing.T) {
	ctx, c := dial(t)
	send(t, ctx, c, message{Type: "hello", Device: "chatka-box", Token: "0123456789abcdef"})
	expect(t, ctx, c, "ready")
	send(t, ctx, c, message{Type: "sleep"})
	if done := expect(t, ctx, c, "done"); done.Action["name"] != "goodbye" {
		t.Fatalf("action %v", done.Action)
	}
}
