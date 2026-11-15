package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
)

// scripted replays fixed replies and records what the agent sent.
type scripted struct {
	replies []llm.Message
	seen    [][]llm.Message
}

func (s *scripted) Chat(_ context.Context, msgs []llm.Message, _ []llm.Tool) (llm.Message, error) {
	s.seen = append(s.seen, msgs)
	if len(s.replies) == 0 {
		return llm.Message{}, errors.New("no more replies")
	}
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

type fakeTools struct{ calls []string }

func (f *fakeTools) Definitions() []llm.Tool {
	return []llm.Tool{{Type: "function", Function: llm.ToolFunction{Name: "get_temp"}}}
}
func (f *fakeTools) Run(_ context.Context, name, args string) (string, error) {
	f.calls = append(f.calls, name+args)
	if name == "broken" {
		return "", errors.New("sensor offline")
	}
	return `{"temp":19}`, nil
}

func call(id, name string) llm.Message {
	return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
		ID: id, Type: "function", Function: llm.FunctionCall{Name: name, Arguments: `{}`},
	}}}
}

func newAgent(c llm.Client, t ToolRunner) *Agent {
	return &Agent{LLM: c, Tools: t, Location: time.UTC,
		Now: func() time.Time { return time.Date(2026, 11, 15, 18, 30, 0, 0, time.UTC) }}
}

func TestAskRunsToolsAndAnswers(t *testing.T) {
	c := &scripted{replies: []llm.Message{
		call("1", "get_temp"),
		{Role: "assistant", Content: "V chatce je **devatenáct** stupňů."},
	}}
	tl := &fakeTools{}
	var conv Conversation
	got, err := newAgent(c, tl).Ask(context.Background(), &conv, "Kolik je stupňů?")
	if err != nil {
		t.Fatal(err)
	}
	if got != "V chatce je devatenáct stupňů." {
		t.Fatalf("answer %q", got)
	}
	if len(tl.calls) != 1 || tl.calls[0] != "get_temp{}" {
		t.Fatalf("tool calls %v", tl.calls)
	}
	last := c.seen[1]
	if m := last[len(last)-1]; m.Role != "tool" || m.ToolCallID != "1" || m.Content != `{"temp":19}` {
		t.Fatalf("tool result not passed back: %+v", m)
	}
	if !strings.Contains(c.seen[0][0].Content, "Nástroje, které teď máš: get_temp.") {
		t.Fatalf("system prompt lacks tool list: %q", c.seen[0][0].Content)
	}
	if !strings.Contains(c.seen[0][0].Content, "neděle, 15. 11. 2026 18:30") {
		t.Fatalf("system prompt lacks date: %q", c.seen[0][0].Content)
	}
	if len(conv.history) != 4 {
		t.Fatalf("history %d messages", len(conv.history))
	}
}

func TestToolErrorIsReportedToModel(t *testing.T) {
	c := &scripted{replies: []llm.Message{call("1", "broken"), {Role: "assistant", Content: "Nevím."}}}
	var conv Conversation
	if _, err := newAgent(c, &fakeTools{}).Ask(context.Background(), &conv, "?"); err != nil {
		t.Fatal(err)
	}
	last := c.seen[1]
	if m := last[len(last)-1]; !strings.Contains(m.Content, "sensor offline") {
		t.Fatalf("error not reported: %+v", m)
	}
}

func TestStepLimit(t *testing.T) {
	c := &scripted{replies: []llm.Message{call("1", "a"), call("2", "a"), call("3", "a"), call("4", "a")}}
	var conv Conversation
	_, err := newAgent(c, &fakeTools{}).Ask(context.Background(), &conv, "?")
	if !errors.Is(err, ErrTooManySteps) {
		t.Fatalf("want ErrTooManySteps, got %v", err)
	}
	if len(conv.history) != 0 {
		t.Fatal("failed turn must not be remembered")
	}
}

func TestHistoryIsTrimmedAtUserMessages(t *testing.T) {
	var conv Conversation
	for i := 0; i < 10; i++ {
		conv.remember([]llm.Message{
			{Role: "user"}, call("x", "t"), {Role: "tool"}, {Role: "assistant"},
		}, 10)
	}
	if len(conv.history) > 10 || conv.history[0].Role != "user" {
		t.Fatalf("history %d, first %q", len(conv.history), conv.history[0].Role)
	}
}

func TestSpeakable(t *testing.T) {
	in := "## Počasí\n- **Dnes** 12 °C\n- zítra `déšť`\n"
	if got := Speakable(in); got != "Počasí Dnes 12 °C zítra déšť" {
		t.Fatalf("%q", got)
	}
}

func TestConversationResetsAfterSilence(t *testing.T) {
	now := time.Date(2026, 11, 15, 20, 0, 0, 0, time.UTC)
	c := &scripted{replies: []llm.Message{
		{Role: "assistant", Content: "a"}, {Role: "assistant", Content: "b"}, {Role: "assistant", Content: "c"},
	}}
	ag := newAgent(c, nil)
	ag.Now = func() time.Time { return now }
	var conv Conversation
	ask := func() {
		t.Helper()
		if _, err := ag.Ask(context.Background(), &conv, "?"); err != nil {
			t.Fatal(err)
		}
	}
	ask()
	now = now.Add(4 * time.Minute)
	ask()
	if got := len(c.seen[1]); got != 4 { // system, previous exchange, question
		t.Fatalf("within 5 min the history must be kept, sent %d messages", got)
	}
	now = now.Add(6 * time.Minute)
	ask()
	if got := len(c.seen[2]); got != 2 { // system, question
		t.Fatalf("after 6 min of silence the history must be gone, sent %d messages", got)
	}
}
