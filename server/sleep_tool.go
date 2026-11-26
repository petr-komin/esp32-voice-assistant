package main

import (
	"context"
	"encoding/json"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/agent"
	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
)

// sleepTool is the built-in tool that puts the device into deep sleep. It
// does not act on anything itself: it marks the current request, and the
// server then sends "done" with the action "sleep" after the spoken answer.
const sleepTool = "go_to_sleep"

var sleepToolDef = llm.Tool{
	Type: "function",
	Function: llm.ToolFunction{
		Name: sleepTool,
		Description: "Uspí krabičku do hlubokého spánku hned po této odpovědi; probudí ji až " +
			"zatřesení. Volej jen tehdy, když uživatel výslovně řekne, ať jdeš spát, se uspíš " +
			"nebo vypneš (\"jdi spát\", \"uspi se\", \"vypni se\"). Na otázku, jestli spát " +
			"umíš, ani na rozloučení typu \"ahoj\" nevolej. Po zavolání se rozluč jednou " +
			"krátkou větou.",
		Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
	},
}

type sleepRequestKey struct{}

// withSleepRequest returns a context in which the sleep tool sets *requested.
func withSleepRequest(ctx context.Context, requested *bool) context.Context {
	return context.WithValue(ctx, sleepRequestKey{}, requested)
}

// deviceTools adds the built-in device tools to the script tools.
type deviceTools struct {
	scripts agent.ToolRunner // may be nil
}

func (d deviceTools) Definitions() []llm.Tool {
	var defs []llm.Tool
	if d.scripts != nil {
		defs = d.scripts.Definitions()
	}
	return append(defs, sleepToolDef)
}

func (d deviceTools) Run(ctx context.Context, name, args string) (string, error) {
	if name != sleepTool {
		if d.scripts == nil {
			return "", errUnknownTool(name)
		}
		return d.scripts.Run(ctx, name, args)
	}
	requested, ok := ctx.Value(sleepRequestKey{}).(*bool)
	if !ok {
		// A goodbye or battery warning: the device sleeps or listens anyway.
		return `{"zprava":"tady uspat nejde"}`, nil
	}
	*requested = true
	return `{"zprava":"krabička usne hned po této odpovědi"}`, nil
}

type errUnknownTool string

func (e errUnknownTool) Error() string { return "unknown tool " + string(e) }
