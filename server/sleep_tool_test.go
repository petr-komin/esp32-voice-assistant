package main

import (
	"context"
	"testing"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
)

func TestSleepToolIsOffered(t *testing.T) {
	defs := deviceTools{}.Definitions()
	if len(defs) != 1 || defs[0].Function.Name != sleepTool {
		t.Fatalf("definitions %+v", defs)
	}
	if _, err := (deviceTools{}).Run(context.Background(), "set_heating", "{}"); err == nil {
		t.Fatal("unknown tool accepted")
	}
}

func TestSleepToolMarksOnlyARequest(t *testing.T) {
	requested := false
	if _, err := (deviceTools{}).Run(withSleepRequest(context.Background(), &requested), sleepTool, "{}"); err != nil || !requested {
		t.Fatalf("requested %v, err %v", requested, err)
	}
	// Outside a request (goodbye, battery warning) it is a harmless no-op.
	if _, err := (deviceTools{}).Run(context.Background(), sleepTool, "{}"); err != nil {
		t.Fatal(err)
	}
}

// sleepyAgent calls the sleep tool the way the real agent would.
type sleepyAgent struct{}

func (sleepyAgent) Ask(ctx context.Context, _ *agent.Conversation, _ string) (string, error) {
	if _, err := (deviceTools{}).Run(ctx, sleepTool, "{}"); err != nil {
		return "", err
	}
	return "Dobrou noc.", nil
}

func TestSpokenSleepCommandEndsWithSleepAction(t *testing.T) {
	ctx, c := dialAssistant(t, &assistant{stt: fakeSTT{"Jdi spát."}, agent: sleepyAgent{}, tts: fakeTTS{}})
	got, done := utterance(t, ctx, c, make([]byte, sampleRate))
	if len(got) == 0 || done.Action["name"] != "sleep" {
		t.Fatalf("reply %d B, action %v", len(got), done.Action)
	}
}
