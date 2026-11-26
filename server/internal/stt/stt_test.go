package stt

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTranscribeSendsRawPCM(t *testing.T) {
	pcm := []byte{1, 2, 3, 4, 5, 6, 7} // odd length: last byte dropped
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/stt" || r.Header.Get("Authorization") != "Bearer k" {
			http.Error(w, "bad path or key", http.StatusUnauthorized)
			return
		}
		mr, err := r.MultipartReader()
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		got := map[string]string{}
		var order []string
		var file []byte
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			b, _ := io.ReadAll(p)
			order = append(order, p.FormName())
			if p.FormName() == "file" {
				file = b
			} else {
				got[p.FormName()] = string(b)
			}
		}
		if order[len(order)-1] != "file" {
			http.Error(w, "file must be last", http.StatusBadRequest)
			return
		}
		if got["model"] != "grok-voice-transcribe-2.0" || got["audio_format"] != "pcm" ||
			got["sample_rate"] != "16000" || got["language"] != "cs" || !bytes.Equal(file, pcm[:6]) {
			http.Error(w, "unexpected fields", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"  Jaké je venku počasí? ","language":"cs","duration":1.2}`))
	}))
	defer srv.Close()

	c := &XAI{BaseURL: srv.URL + "/v1", APIKey: "k", Language: "cs"}
	text, err := c.Transcribe(context.Background(), pcm)
	if err != nil {
		t.Fatal(err)
	}
	if text != "Jaké je venku počasí?" {
		t.Fatalf("got %q", text)
	}
}

func TestTranscribeErrors(t *testing.T) {
	status, body := http.StatusOK, `{"language":"cs"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := &XAI{BaseURL: srv.URL}
	ctx := context.Background()

	if _, err := c.Transcribe(ctx, []byte{0, 0}); err == nil {
		t.Error("response without text accepted")
	}
	status, body = http.StatusUnauthorized, `{"error":"bad key"}`
	if _, err := c.Transcribe(ctx, []byte{0, 0}); err == nil {
		t.Error("HTTP 401 accepted")
	}
	if _, err := c.Transcribe(ctx, nil); err == nil {
		t.Error("empty audio accepted")
	}
	if _, err := c.Transcribe(ctx, make([]byte, maxAudioSize+2)); err == nil {
		t.Error("overlong audio accepted")
	}
}

func TestTranscribeEmptySpeech(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"text":""}`))
	}))
	defer srv.Close()
	text, err := (&XAI{BaseURL: srv.URL}).Transcribe(context.Background(), []byte{0, 0})
	if err != nil || text != "" {
		t.Fatalf("got %q, %v", text, err)
	}
}
