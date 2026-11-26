// Command voice-send plays the device's part of the protocol: it sends a
// recording to the voice server and saves the spoken reply. It is for testing
// the server without hardware.
//
//	voice-send -url ws://127.0.0.1:8093/voice question.wav [-out reply.wav]
//
// The input is a 16 kHz 16-bit mono WAV (as saved in server/recordings/) or raw
// PCM in that format. The token is read from VOICE_TOKEN.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/coder/websocket"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/tts"
)

const (
	sampleRate = 16000
	frameBytes = sampleRate / 10 * 2 // 100 ms, like the device
)

type message struct {
	Type   string         `json:"type"`
	Device string         `json:"device,omitempty"`
	Token  string         `json:"token,omitempty"`
	FW     string         `json:"fw,omitempty"`
	Format string         `json:"format,omitempty"`
	Rate   int            `json:"rate,omitempty"`
	Code   string         `json:"code,omitempty"`
	Action map[string]any `json:"action,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	url := flag.String("url", "ws://127.0.0.1:8093/voice", "server WebSocket URL")
	device := flag.String("device", "voice-send", "device id")
	out := flag.String("out", "reply.wav", "where to save the reply")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: voice-send [-url URL] [-out reply.wav] recording.wav")
	}
	token := os.Getenv("VOICE_TOKEN")
	if token == "" {
		return errors.New("VOICE_TOKEN must be set")
	}
	data, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		return err
	}
	pcm, err := pcmFromFile(data)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, *url, nil)
	if err != nil {
		return err
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)

	send := func(m message) error {
		b, _ := json.Marshal(m)
		return c.Write(ctx, websocket.MessageText, b)
	}
	if err := send(message{Type: "hello", Device: *device, Token: token, FW: "voice-send"}); err != nil {
		return err
	}
	if _, err := expect(ctx, c, "ready"); err != nil {
		return err
	}
	if err := send(message{Type: "start", Format: "pcm16", Rate: sampleRate}); err != nil {
		return err
	}
	if _, err := expect(ctx, c, "ack"); err != nil {
		return err
	}
	for i := 0; i < len(pcm); i += frameBytes {
		if err := c.Write(ctx, websocket.MessageBinary, pcm[i:min(i+frameBytes, len(pcm))]); err != nil {
			return err
		}
	}
	sent := time.Now()
	if err := send(message{Type: "end"}); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "sent %.1f s of audio\n", float64(len(pcm))/2/sampleRate)

	if _, err := expect(ctx, c, "thinking"); err != nil {
		return err
	}
	if _, err := expect(ctx, c, "audio_start"); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "reply starts after %.1f s\n", time.Since(sent).Seconds())

	var reply []byte
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if typ == websocket.MessageBinary {
			reply = append(reply, b...)
			continue
		}
		var m message
		if json.Unmarshal(b, &m) != nil || m.Type != "done" {
			return fmt.Errorf("expected done, got %s", b)
		}
		fmt.Fprintf(os.Stderr, "done %v: %.1f s of reply audio\n", m.Action, float64(len(reply))/2/sampleRate)
		break
	}
	c.Close(websocket.StatusNormalClosure, "")
	if err := os.WriteFile(*out, tts.WAV(reply), 0o644); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "saved", *out)
	return nil
}

// expect reads one control message and fails on anything else, including an error.
func expect(ctx context.Context, c *websocket.Conn, want string) (message, error) {
	typ, b, err := c.Read(ctx)
	if err != nil {
		return message{}, err
	}
	var m message
	if typ != websocket.MessageText || json.Unmarshal(b, &m) != nil {
		return message{}, fmt.Errorf("expected %s, got a binary frame", want)
	}
	if m.Type == "error" {
		return m, fmt.Errorf("server error %q", m.Code)
	}
	if m.Type != want {
		return m, fmt.Errorf("expected %s, got %s", want, b)
	}
	return m, nil
}

// pcmFromFile accepts a 16 kHz mono 16-bit WAV or raw PCM.
func pcmFromFile(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return b[:len(b)&^1], nil
	}
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:p+8]))
		body := b[p+8:]
		if size > len(body) {
			size = len(body)
		}
		switch id {
		case "fmt ":
			if size < 16 || binary.LittleEndian.Uint16(body[0:2]) != 1 ||
				binary.LittleEndian.Uint16(body[2:4]) != 1 ||
				binary.LittleEndian.Uint32(body[4:8]) != sampleRate ||
				binary.LittleEndian.Uint16(body[14:16]) != 16 {
				return nil, errors.New("WAV must be PCM, mono, 16 kHz, 16 bit")
			}
		case "data":
			return bytes.Clone(body[:size&^1]), nil
		}
		p += 8 + size + size%2
	}
	return nil, errors.New("WAV without a data chunk")
}
