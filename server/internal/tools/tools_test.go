package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newDir writes tool manifests and scripts into a fresh directory.
func newDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const echoManifest = `{
  "name": "echo_args",
  "description": "Prints its arguments.",
  "parameters": {"type": "object", "properties": {
    "city": {"type": "string", "maxLength": 10},
    "days": {"type": "integer", "minimum": 1, "maximum": 7},
    "unit": {"type": "string", "enum": ["c", "f"]}
  }, "required": ["city"]},
  "command": ["echo.sh"],
  "env": ["SECRET_OK"]
}`

func TestRunPassesValidatedArgsOnStdin(t *testing.T) {
	dir := newDir(t, map[string]string{
		"echo.json": echoManifest,
		"echo.sh":   "#!/bin/sh\ncat\necho \" env=$SECRET_OK other=${OTHER:-unset}\"\n",
	})
	t.Setenv("SECRET_OK", "yes")
	t.Setenv("OTHER", "leak")
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), "echo_args", `{"city":"Brno; rm -rf /","days":3}`)
	if err == nil {
		t.Fatalf("city longer than maxLength accepted: %q", out)
	}
	out, err = r.Run(context.Background(), "echo_args", `{"city":"Brno","days":3}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"city":"Brno"`) || !strings.Contains(out, "env=yes other=unset") {
		t.Fatalf("unexpected output %q", out)
	}
}

func TestRunRejectsBadArguments(t *testing.T) {
	dir := newDir(t, map[string]string{"echo.json": echoManifest, "echo.sh": "#!/bin/sh\ncat\n"})
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{
		`not json`, `[]`, `{}`, `{"city":1}`, `{"city":"a","days":0}`, `{"city":"a","days":1.5}`,
		`{"city":"a","unit":"k"}`, `{"city":"a","extra":true}`,
	} {
		if _, err := r.Run(context.Background(), "echo_args", args); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	if _, err := r.Run(context.Background(), "nope", "{}"); !errors.Is(err, ErrUnknownTool) {
		t.Errorf("unknown tool: %v", err)
	}
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	dir := newDir(t, map[string]string{
		"slow.json": `{"name":"slow","description":"d","command":["slow.sh"],"timeout_seconds":1}`,
		"slow.sh":   "#!/bin/sh\nsleep 30 &\nsleep 30\n",
	})
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Run(context.Background(), "slow", "")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("want timeout, got %v", err)
	}
}

func TestRunCapsOutput(t *testing.T) {
	dir := newDir(t, map[string]string{
		"big.json": `{"name":"big","description":"d","command":["big.sh"]}`,
		"big.sh":   "#!/bin/sh\nhead -c 100000 /dev/zero | tr '\\0' x\n",
	})
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), "big", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > maxOutputBytes+100 || !strings.HasSuffix(out, "[output truncated]") {
		t.Fatalf("output not capped: %d bytes", len(out))
	}
}

func TestLoadRejectsUnsafeManifests(t *testing.T) {
	cases := map[string]map[string]string{
		"outside dir": {"x.json": `{"name":"x","description":"d","command":["../../bin/sh"]}`},
		"bad name":    {"x.json": `{"name":"X-1","description":"d","command":["x.sh"]}`, "x.sh": "#!/bin/sh\n"},
		"not exec":    {"x.json": `{"name":"x","description":"d","command":["x.txt"]}`, "x.txt": "hi"},
		"nested type": {"x.json": `{"name":"x","description":"d","command":["x.sh"],"parameters":{"type":"object","properties":{"a":{"type":"array"}}}}`, "x.sh": "#!/bin/sh\n"},
		"unknown key": {"x.json": `{"name":"x","description":"d","command":["x.sh"],"shell":true}`, "x.sh": "#!/bin/sh\n"},
	}
	for name, files := range cases {
		if _, err := Load(newDir(t, files)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestBundledToolsLoad(t *testing.T) {
	r, err := Load("../../tools")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Definitions()) == 0 {
		t.Fatal("no bundled tools")
	}
}

func TestToolWithMissingRequiredEnvIsHidden(t *testing.T) {
	dir := newDir(t, map[string]string{
		"x.json": `{"name":"x","description":"d","command":["x.sh"],"requires_env":["X_KEY"]}`,
		"x.sh":   "#!/bin/sh\necho \"key=$X_KEY\"\n",
	})
	t.Setenv("X_KEY", "")
	r, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Names()) != 0 || len(r.Skipped()) != 1 {
		t.Fatalf("names %v, skipped %v", r.Names(), r.Skipped())
	}
	t.Setenv("X_KEY", "secret")
	if r, err = Load(dir); err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), "x", "{}")
	if err != nil || strings.TrimSpace(out) != "key=secret" {
		t.Fatalf("%q %v", out, err)
	}
}
