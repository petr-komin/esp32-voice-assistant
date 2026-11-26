// Command server is the voice service for the ESP32 voice terminal.
//
// A recorded utterance is transcribed, answered by the agent (a language model
// that may call tool scripts) and sent back as speech. Without LLM_API_KEY the
// server runs as an echo service, returning the audio it received, which is
// enough to test the device's microphone, speaker and connection.
// The device protocol is described in docs/protocol.md.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // Europe/Prague in minimal images

	"github.com/coder/websocket"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/stt"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/tools"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/tts"
)

const (
	sampleRate     = 16000
	frameBytes     = sampleRate / 10 * 2 // 100 ms of 16-bit mono audio
	maxAudioBytes  = 30 * sampleRate * 2 // 30 s per utterance
	maxMessageSize = 64 * 1024
	helloTimeout   = 5 * time.Second
	idleTimeout    = 120 * time.Second // matches proxy_read_timeout in nginx
	authFailDelay  = time.Second       // slows down token guessing
	shutdownGrace  = 10 * time.Second
)

// message is a control message carried in a text frame. Each type uses a subset of the fields.
type message struct {
	Type   string `json:"type"`
	Device string `json:"device,omitempty"`
	Token  string `json:"token,omitempty"`
	FW     string `json:"fw,omitempty"`
	// Battery voltage and estimated charge in hello and start; absent on USB power.
	BatteryMV  int            `json:"battery_mv,omitempty"`
	BatteryPct *int           `json:"battery_pct,omitempty"`
	Format     string         `json:"format,omitempty"`
	Rate       int            `json:"rate,omitempty"`
	Code       string         `json:"code,omitempty"`
	Action     map[string]any `json:"action,omitempty"`
}

type server struct {
	token     string
	recordDir string      // when set, every utterance is saved here as WAV
	assistant *assistant  // nil: echo the audio back
	echoSTT   transcriber // echo mode: transcribe and log what was said (optional)
	log       *slog.Logger
}

// deviceID is the format scripts/provision.sh enforces.
var deviceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// protocolError is reported to the device as {"type":"error"} before the connection is closed.
type protocolError struct {
	code   string
	detail string
}

func (e *protocolError) Error() string { return e.code + ": " + e.detail }

func (s *server) handleVoice(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(maxMessageSize)

	remote := r.Header.Get("X-Real-IP")
	if remote == "" {
		remote = r.RemoteAddr
	}
	log := s.log.With("remote", remote)

	err = s.session(r.Context(), c, log)
	var pe *protocolError
	switch {
	case err == nil, websocket.CloseStatus(err) == websocket.StatusNormalClosure,
		websocket.CloseStatus(err) == websocket.StatusGoingAway:
		log.Info("connection closed")
		c.Close(websocket.StatusNormalClosure, "")
	case errors.As(err, &pe):
		log.Warn("protocol error", "code", pe.code, "detail", pe.detail)
		if pe.code == "auth" {
			time.Sleep(authFailDelay)
		}
		_ = writeJSON(r.Context(), c, message{Type: "error", Code: pe.code})
		c.Close(websocket.StatusPolicyViolation, pe.code)
	default:
		log.Warn("connection lost", "err", err)
	}
}

func (s *server) session(ctx context.Context, c *websocket.Conn, log *slog.Logger) error {
	hello, err := readHello(ctx, c)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(hello.Token), []byte(s.token)) != 1 {
		return &protocolError{"auth", "invalid token from device " + hello.Device}
	}
	if !deviceID.MatchString(hello.Device) {
		return &protocolError{"protocol", "invalid device id"}
	}
	log = log.With("device", hello.Device, "fw", hello.FW)
	var bat battery
	bat.update(hello)
	if bat.level() != batteryUnknown {
		log.Info("device connected", "battery_mv", bat.mv, "battery_pct", bat.pct)
	} else {
		log.Info("device connected")
	}

	// A nearly empty battery is announced before the device starts listening.
	if s.assistant != nil && bat.level() == batteryCritical {
		if warning, err := s.assistant.batteryWarning(ctx, bat, log); err != nil {
			log.Warn("battery warning failed", "err", err)
		} else if err := s.respond(ctx, c, warning, "battery_warning"); err != nil {
			return err
		}
	}
	if err := writeJSON(ctx, c, message{Type: "ready"}); err != nil {
		return err
	}

	var audio []byte
	recording := false
	var startedAt time.Time

	for {
		readCtx, cancel := context.WithTimeout(ctx, idleTimeout)
		typ, data, err := c.Read(readCtx)
		cancel()
		if err != nil {
			return err
		}

		if typ == websocket.MessageBinary {
			if !recording {
				return &protocolError{"protocol", "audio outside start/end"}
			}
			if len(audio)+len(data) > maxAudioBytes {
				return &protocolError{"too_long", "utterance longer than 30 s"}
			}
			audio = append(audio, data...)
			continue
		}

		var msg message
		if err := json.Unmarshal(data, &msg); err != nil {
			return &protocolError{"protocol", "malformed JSON"}
		}
		switch msg.Type {
		case "start":
			if msg.Format != "pcm16" || msg.Rate != sampleRate {
				return &protocolError{"format", fmt.Sprintf("unsupported %s/%d", msg.Format, msg.Rate)}
			}
			bat.update(msg)
			audio = audio[:0]
			recording = true
			startedAt = time.Now()
			if err := writeJSON(ctx, c, message{Type: "ack"}); err != nil {
				return err
			}
		case "end":
			if !recording {
				return &protocolError{"protocol", "end without start"}
			}
			recording = false
			log.Info("utterance received",
				"bytes", len(audio),
				"seconds", float64(len(audio))/2/sampleRate,
				"took", time.Since(startedAt).Round(time.Millisecond))
			if err := writeJSON(ctx, c, message{Type: "thinking"}); err != nil {
				return err
			}
			s.save(audio, hello.Device, log)
			reply, action := audio, "echo"
			if s.assistant == nil && s.echoSTT != nil {
				// Runs beside the echo, so the reply is not delayed.
				go s.logTranscript(append([]byte(nil), audio...), log)
			}
			if s.assistant != nil {
				start := time.Now()
				reply, action, err = s.assistant.reply(ctx, hello.Device, audio, bat, log)
				if err != nil {
					return err
				}
				log.Info("reply ready", "action", action, "ms", time.Since(start).Milliseconds())
			}
			if err := s.respond(ctx, c, reply, action); err != nil {
				return err
			}
		case "sleep":
			if recording {
				return &protocolError{"protocol", "sleep during an utterance"}
			}
			log.Info("device going to sleep")
			var farewell []byte
			if s.assistant != nil {
				if farewell, err = s.assistant.goodbye(ctx, log); err != nil {
					return err
				}
			}
			// Echo mode has nothing to say; done alone lets the device sleep.
			// The connection stays open: closing it now would cut off the
			// audio still buffered on the device, which disconnects itself.
			if len(farewell) == 0 {
				err = writeJSON(ctx, c, message{Type: "done", Action: map[string]any{"name": "goodbye", "bytes": 0}})
			} else {
				err = s.respond(ctx, c, farewell, "goodbye")
			}
			if err != nil {
				return err
			}
		default:
			return &protocolError{"protocol", "unknown message type " + msg.Type}
		}
	}
}

func readHello(ctx context.Context, c *websocket.Conn) (message, error) {
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	typ, data, err := c.Read(ctx)
	if err != nil {
		return message{}, err
	}
	var msg message
	if typ != websocket.MessageText || json.Unmarshal(data, &msg) != nil || msg.Type != "hello" {
		return message{}, &protocolError{"protocol", "first message must be hello"}
	}
	return msg, nil
}

// respond sends the spoken reply in frames, then "done".
func (s *server) respond(ctx context.Context, c *websocket.Conn, audio []byte, action string) error {
	if err := writeJSON(ctx, c, message{Type: "audio_start", Format: "pcm16", Rate: sampleRate}); err != nil {
		return err
	}
	for start := 0; start < len(audio); start += frameBytes {
		end := min(start+frameBytes, len(audio))
		if err := c.Write(ctx, websocket.MessageBinary, audio[start:end]); err != nil {
			return err
		}
	}
	return writeJSON(ctx, c, message{Type: "done", Action: map[string]any{"name": action, "bytes": len(audio)}})
}

func writeJSON(ctx context.Context, c *websocket.Conn, msg message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageText, data)
}

func (s *server) save(audio []byte, device string, log *slog.Logger) {
	if s.recordDir == "" {
		return
	}
	// filepath.Base keeps a hostile device name from escaping recordDir.
	name := filepath.Join(s.recordDir,
		fmt.Sprintf("%s_%s.wav", time.Now().Format("2006-01-02_15-04-05"), filepath.Base(device)))
	if err := os.WriteFile(name, wav(audio), 0o640); err != nil {
		log.Warn("cannot save recording", "err", err)
		return
	}
	log.Info("recording saved", "file", name)
}

// wav wraps 16-bit mono PCM in a WAV header so it can be played in any player.
func wav(pcm []byte) []byte {
	h := make([]byte, 44, 44+len(pcm))
	copy(h[0:], "RIFF")
	binary.LittleEndian.PutUint32(h[4:], uint32(36+len(pcm)))
	copy(h[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(h[16:], 16) // fmt chunk size
	binary.LittleEndian.PutUint16(h[20:], 1)  // PCM
	binary.LittleEndian.PutUint16(h[22:], 1)  // mono
	binary.LittleEndian.PutUint32(h[24:], sampleRate)
	binary.LittleEndian.PutUint32(h[28:], sampleRate*2) // byte rate
	binary.LittleEndian.PutUint16(h[32:], 2)            // block align
	binary.LittleEndian.PutUint16(h[34:], 16)           // bits per sample
	copy(h[36:], "data")
	binary.LittleEndian.PutUint32(h[40:], uint32(len(pcm)))
	return append(h, pcm...)
}

func (s *server) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /voice", s.handleVoice)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

func main() {
	// JSON for log collectors; LOG_FORMAT=text for a person watching a console.
	var handler slog.Handler = slog.NewJSONHandler(os.Stdout, nil)
	if os.Getenv("LOG_FORMAT") == "text" {
		handler = slog.NewTextHandler(os.Stdout, nil)
	}
	log := slog.New(handler)

	s := &server{
		token:     os.Getenv("VOICE_TOKEN"),
		recordDir: os.Getenv("RECORD_DIR"),
		log:       log,
	}
	if len(s.token) < 16 {
		log.Error("VOICE_TOKEN must be set and at least 16 characters long")
		os.Exit(1)
	}
	if os.Getenv("ECHO") == "1" {
		// Echo for testing the device; with an API key, also show what was said.
		if key := os.Getenv("LLM_API_KEY"); key != "" {
			s.echoSTT = newSTT(key)
		}
		log.Info("echo mode: the received audio is sent back", "transcribe", s.echoSTT != nil)
	} else {
		a, err := newAssistant(log)
		if err != nil {
			log.Error("cannot configure the assistant", "err", err)
			os.Exit(1)
		}
		s.assistant = a
		if a == nil {
			log.Warn("LLM_API_KEY not set: echo mode, the received audio is sent back")
		}
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8090"
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           s.mux(),
		ReadHeaderTimeout: 5 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Info("listening", "addr", addr, "record_dir", s.recordDir, "echo", s.assistant == nil)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("server failed", "err", err)
		os.Exit(1)
	}
}

// newAssistant builds the speech pipeline from the environment (see
// secrets/server.env.example). It returns nil without LLM_API_KEY.
func newAssistant(log *slog.Logger) (*assistant, error) {
	key := os.Getenv("LLM_API_KEY")
	if key == "" {
		return nil, nil
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		return nil, errors.New("LLM_MODEL must be set")
	}
	reg, err := tools.Load(envOr("TOOLS_DIR", "/tools"))
	if err != nil {
		return nil, fmt.Errorf("tools: %w", err)
	}
	loc, err := time.LoadLocation(envOr("TZ", "Europe/Prague"))
	if err != nil {
		return nil, err
	}
	base := envOr("LLM_BASE_URL", "https://api.x.ai/v1")
	lang := envOr("TTS_LANGUAGE", "cs")
	log.Info("assistant", "model", model, "tools", strings.Join(append(reg.Names(), sleepTool), ","),
		"not_configured", strings.Join(reg.Skipped(), ","))
	return &assistant{
		stt: newSTT(key),
		agent: &agent.Agent{
			LLM:      &llm.OpenAI{BaseURL: base, APIKey: key, Model: model, MaxTokens: 400},
			Tools:    deviceTools{scripts: reg},
			Location: loc,
			Log:      log,
		},
		tts: &tts.XAI{
			BaseURL:  envOr("TTS_BASE_URL", base),
			APIKey:   envOr("TTS_API_KEY", key),
			Voice:    envOr("TTS_VOICE", "ara"),
			Language: lang,
		},
	}, nil
}

func newSTT(key string) *stt.XAI {
	return &stt.XAI{
		BaseURL:  envOr("STT_BASE_URL", envOr("LLM_BASE_URL", "https://api.x.ai/v1")),
		APIKey:   envOr("STT_API_KEY", key),
		Language: envOr("STT_LANGUAGE", envOr("TTS_LANGUAGE", "cs")),
	}
}

// logTranscript logs what was said in an echoed recording.
func (s *server) logTranscript(audio []byte, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), replyTimeout)
	defer cancel()
	start := time.Now()
	text, err := s.echoSTT.Transcribe(ctx, audio)
	if err != nil {
		log.Warn("transcription failed", "err", err)
		return
	}
	log.Info("heard", "text", text, "ms", time.Since(start).Milliseconds())
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
