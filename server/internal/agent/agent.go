// Package agent turns a user's utterance into a short spoken reply. The model
// may call tools (helper scripts) to fetch data before it answers.
package agent

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
)

//go:embed system_prompt.txt
var DefaultSystemPrompt string

// ToolRunner executes tools on behalf of the model.
type ToolRunner interface {
	Definitions() []llm.Tool
	Run(ctx context.Context, name, args string) (string, error)
}

// ErrTooManySteps means the model kept calling tools without answering.
var ErrTooManySteps = errors.New("agent: too many tool steps")

// Agent holds the configuration shared by all conversations.
type Agent struct {
	LLM          llm.Client
	Tools        ToolRunner // may be nil
	SystemPrompt string
	MaxSteps     int           // model calls per utterance; default 4
	MaxHistory   int           // messages kept between utterances; default 20
	IdleReset    time.Duration // forget the conversation after this silence; default 5 min
	Location     *time.Location
	Now          func() time.Time
	Log          *slog.Logger
}

// Conversation is the memory of one device or console session.
type Conversation struct {
	history []llm.Message
	last    time.Time // end of the last answered utterance
	status  string    // current state of the device, e.g. its battery
}

// SetStatus sets what the model is told about the device's current state
// (battery and the like). It goes into the system prompt of every call, not
// into the history, so the model always sees only the latest value.
func (c *Conversation) SetStatus(s string) { c.status = s }

// Reset forgets the conversation; the device status stays.
func (c *Conversation) Reset() { c.history, c.last = nil, time.Time{} }

// Ask answers one utterance and remembers the exchange.
func (a *Agent) Ask(ctx context.Context, conv *Conversation, text string) (string, error) {
	maxSteps := a.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 4
	}
	log := a.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	var defs []llm.Tool
	if a.Tools != nil {
		defs = a.Tools.Definitions()
	}

	// A question after a long pause starts a new conversation: "and tomorrow?"
	// in the morning must not continue last night's talk.
	idle := a.IdleReset
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	if !conv.last.IsZero() && a.now().Sub(conv.last) > idle {
		log.Info("conversation reset after silence", "idle", a.now().Sub(conv.last).Round(time.Second))
		conv.Reset()
	}

	turn := []llm.Message{{Role: "user", Content: text}}
	for step := 0; step < maxSteps; step++ {
		msgs := append([]llm.Message{a.system(defs, conv.status)}, conv.history...)
		msgs = append(msgs, turn...)
		// The last step gets no tools, so the model has to answer.
		stepDefs := defs
		if step == maxSteps-1 {
			stepDefs = nil
		}
		reply, err := a.LLM.Chat(ctx, msgs, stepDefs)
		if err != nil {
			return "", err
		}
		turn = append(turn, reply)
		if len(reply.ToolCalls) == 0 {
			conv.remember(turn, a.MaxHistory)
			conv.last = a.now()
			return Speakable(reply.Content), nil
		}
		for _, call := range reply.ToolCalls {
			start := time.Now()
			out, err := a.runTool(ctx, call)
			log.Info("tool call", "tool", call.Function.Name, "args", call.Function.Arguments,
				"ms", time.Since(start).Milliseconds(), "error", errString(err))
			if err != nil {
				out = toolError(err)
			}
			turn = append(turn, llm.Message{Role: "tool", ToolCallID: call.ID, Content: out})
		}
	}
	return "", ErrTooManySteps
}

func (a *Agent) runTool(ctx context.Context, call llm.ToolCall) (string, error) {
	if a.Tools == nil {
		return "", fmt.Errorf("unknown tool %q", call.Function.Name)
	}
	return a.Tools.Run(ctx, call.Function.Name, call.Function.Arguments)
}

func (a *Agent) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *Agent) system(tools []llm.Tool, status string) llm.Message {
	prompt := a.SystemPrompt
	if prompt == "" {
		prompt = DefaultSystemPrompt
	}
	loc := a.Location
	if loc == nil {
		loc = time.Local
	}
	t := a.now().In(loc)
	prompt += fmt.Sprintf("\nAktuální datum a čas: %s, %s.\n", czechWeekday[t.Weekday()], t.Format("2. 1. 2006 15:04"))
	if status != "" {
		prompt += status + "\n"
	}
	// The model cannot tell a missing tool from one it has not thought of; name
	// what is available so that it says "that is not possible yet" instead of
	// promising an action it cannot take. Only actions need a tool: without
	// saying so, the model also refused general questions and small talk.
	names := make([]string, 0, len(tools))
	for _, tl := range tools {
		names = append(names, tl.Function.Name)
	}
	if len(names) == 0 {
		names = append(names, "žádné")
	}
	prompt += "Nástroje, které teď máš: " + strings.Join(names, ", ") + ". Činnosti, na které nemáš nástroj, neslibuj. Na otázky a povídání žádný nástroj nepotřebuješ.\n"
	return llm.Message{Role: "system", Content: prompt}
}

// remember appends a finished turn and drops the oldest turns beyond the limit.
// History is cut only at user messages, so tool calls stay paired with results.
func (c *Conversation) remember(turn []llm.Message, limit int) {
	if limit <= 0 {
		limit = 20
	}
	c.history = append(c.history, turn...)
	for len(c.history) > limit {
		next := -1
		for i := 1; i < len(c.history); i++ {
			if c.history[i].Role == "user" {
				next = i
				break
			}
		}
		if next < 0 {
			c.history = nil
			return
		}
		c.history = c.history[next:]
	}
}

func toolError(err error) string {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(b)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var czechWeekday = [...]string{"neděle", "pondělí", "úterý", "středa", "čtvrtek", "pátek", "sobota"}

// Speakable removes formatting that a text-to-speech engine would read aloud
// or stumble over (Markdown emphasis, headings, bullets, code marks).
func Speakable(s string) string {
	r := strings.NewReplacer("**", "", "__", "", "`", "", "#", "")
	lines := strings.Split(r.Replace(s), "\n")
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		l = strings.TrimLeft(l, "*-• ")
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}
