package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatSendsToolsAndParsesToolCalls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != "m" || len(req.Tools) != 1 {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"",
			"tool_calls":[{"id":"c1","type":"function","function":{"name":"get","arguments":"{\"days\":2}"}}]},
			"finish_reason":"tool_calls"}]}`))
	}))
	defer srv.Close()

	c := &OpenAI{BaseURL: srv.URL + "/v1/", APIKey: "k", Model: "m"}
	msg, err := c.Chat(context.Background(), []Message{{Role: "user", Content: "hi"}},
		[]Tool{{Type: "function", Function: ToolFunction{Name: "get", Parameters: json.RawMessage(`{}`)}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].Function.Arguments != `{"days":2}` {
		t.Fatalf("%+v", msg)
	}
}

func TestChatReportsHTTPErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, strings.Repeat("x", 1000), http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := (&OpenAI{BaseURL: srv.URL, Model: "m"}).Chat(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || len(err.Error()) > 400 {
		t.Fatalf("%v", err)
	}
}
