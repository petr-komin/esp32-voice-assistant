// Package tools runs the helper scripts the language model may call to fetch
// data (weather, sensor readings, ...).
//
// Each tool is a JSON manifest in the tools directory next to its executable:
//
//	{
//	  "name": "get_weather_forecast",
//	  "description": "Weather forecast for the cabin for the next days.",
//	  "parameters": {"type": "object", "properties": {"days": {"type": "integer", "minimum": 1, "maximum": 7}}},
//	  "command": ["weather.sh"],
//	  "timeout_seconds": 10,
//	  "env": ["WEATHER_LAT", "WEATHER_LON"]
//	}
//
// "requires_env" lists variables that must be set and non-empty; until they
// are, the tool is not offered to the model at all (e.g. an API not yet
// configured). They are passed to the tool like "env".
//
// Model output is untrusted, so a tool runs under these rules:
//   - only executables declared in a manifest, inside the tools directory, no shell;
//   - arguments are validated against the declared parameters and passed as JSON
//     on stdin, never on the command line;
//   - a minimal environment: PATH, LANG, TZ and the variables the manifest lists;
//   - a timeout that kills the whole process group, and capped output.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/petr-komin/esp32-voice-assistant/server/internal/llm"
)

const (
	defaultTimeout = 10 * time.Second
	maxTimeout     = 60 * time.Second
	maxOutputBytes = 8 * 1024
	maxStderrBytes = 2 * 1024
	maxArgsBytes   = 4 * 1024
)

var (
	nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	envRe  = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// Manifest is the on-disk description of a tool.
type Manifest struct {
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Parameters     json.RawMessage `json:"parameters"`
	Command        []string        `json:"command"`
	TimeoutSeconds int             `json:"timeout_seconds"`
	Env            []string        `json:"env"`
	RequiresEnv    []string        `json:"requires_env"`
}

type tool struct {
	manifest Manifest
	schema   *schema
	path     string // absolute path of the executable
	timeout  time.Duration
}

// Registry holds the tools loaded from a directory.
type Registry struct {
	dir     string
	tools   map[string]*tool
	env     func(string) (string, bool)
	skipped []string
}

// Load reads every *.json manifest in dir.
func Load(dir string) (*Registry, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(abs, "*.json"))
	if err != nil {
		return nil, err
	}
	r := &Registry{dir: abs, tools: map[string]*tool{}, env: os.LookupEnv}
	for _, f := range files {
		t, err := loadTool(abs, f)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		if missing := r.missingEnv(t.manifest.RequiresEnv); missing != "" {
			r.skipped = append(r.skipped, t.manifest.Name+" (needs "+missing+")")
			continue
		}
		if _, dup := r.tools[t.manifest.Name]; dup {
			return nil, fmt.Errorf("%s: duplicate tool %q", filepath.Base(f), t.manifest.Name)
		}
		r.tools[t.manifest.Name] = t
	}
	return r, nil
}

func (r *Registry) missingEnv(names []string) string {
	for _, n := range names {
		if v, ok := r.env(n); !ok || v == "" {
			return n
		}
	}
	return ""
}

// Skipped lists tools left out because their required environment is not set.
func (r *Registry) Skipped() []string { return r.skipped }

func loadTool(dir, file string) (*tool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var m Manifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if !nameRe.MatchString(m.Name) {
		return nil, fmt.Errorf("invalid name %q", m.Name)
	}
	if strings.TrimSpace(m.Description) == "" {
		return nil, errors.New("missing description")
	}
	if len(m.Command) == 0 {
		return nil, errors.New("missing command")
	}
	if len(m.Parameters) == 0 {
		m.Parameters = json.RawMessage(`{"type":"object","properties":{}}`)
	}
	s, err := parseSchema(m.Parameters)
	if err != nil {
		return nil, fmt.Errorf("parameters: %w", err)
	}
	m.Env = append(m.Env, m.RequiresEnv...)
	for _, e := range m.Env {
		if !envRe.MatchString(e) {
			return nil, fmt.Errorf("invalid env name %q", e)
		}
	}

	// The executable must be a regular file inside the tools directory.
	path, err := filepath.EvalSymlinks(filepath.Join(dir, m.Command[0]))
	if err != nil {
		return nil, fmt.Errorf("command: %w", err)
	}
	if rel, err := filepath.Rel(dir, path); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("command %q is outside the tools directory", m.Command[0])
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return nil, fmt.Errorf("command %q is not an executable file", m.Command[0])
	}
	if st.Mode().Perm()&0o002 != 0 {
		return nil, fmt.Errorf("command %q is world-writable", m.Command[0])
	}

	timeout := defaultTimeout
	if m.TimeoutSeconds > 0 {
		timeout = time.Duration(m.TimeoutSeconds) * time.Second
	}
	timeout = min(timeout, maxTimeout)
	return &tool{manifest: m, schema: s, path: path, timeout: timeout}, nil
}

// Names lists the loaded tools in alphabetical order.
func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.tools))
	for n := range r.tools {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Definitions returns the tool declarations for the model.
func (r *Registry) Definitions() []llm.Tool {
	defs := make([]llm.Tool, 0, len(r.tools))
	for _, n := range r.Names() {
		m := r.tools[n].manifest
		defs = append(defs, llm.Tool{Type: "function", Function: llm.ToolFunction{
			Name: m.Name, Description: m.Description, Parameters: m.Parameters,
		}})
	}
	return defs
}

// ErrUnknownTool is returned for a tool name that is not in the registry.
var ErrUnknownTool = errors.New("unknown tool")

// Run validates the arguments and runs the tool. It returns the tool's stdout.
func (r *Registry) Run(ctx context.Context, name, args string) (string, error) {
	t, ok := r.tools[name]
	if !ok {
		return "", fmt.Errorf("%w %q", ErrUnknownTool, name)
	}
	if len(args) > maxArgsBytes {
		return "", errors.New("arguments too long")
	}
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	var parsed any
	if err := json.Unmarshal([]byte(args), &parsed); err != nil {
		return "", fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	if err := t.schema.validate(parsed); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	canonical, err := json.Marshal(parsed)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, t.path, t.manifest.Command[1:]...)
	cmd.Dir = r.dir
	cmd.Env = r.environment(t.manifest.Env)
	cmd.Stdin = bytes.NewReader(canonical)
	stdout := &cappedBuffer{max: maxOutputBytes}
	stderr := &cappedBuffer{max: maxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// Own process group, so a timeout also kills whatever the script started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second

	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("timed out after %s", t.timeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("%w: %s", err, msg)
	}
	out := stdout.String()
	if stdout.truncated {
		out += "\n[output truncated]"
	}
	return out, nil
}

func (r *Registry) environment(extra []string) []string {
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8"}
	for _, k := range append([]string{"TZ"}, extra...) {
		if v, ok := r.env(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// cappedBuffer keeps the first max bytes and silently drops the rest, so a
// chatty tool cannot exhaust memory and never blocks on a full pipe.
type cappedBuffer struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.max - b.buf.Len()
	if room <= 0 {
		b.truncated = b.truncated || len(p) > 0
		return len(p), nil
	}
	if len(p) > room {
		b.buf.Write(p[:room])
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) String() string { return strings.ToValidUTF8(b.buf.String(), "") }
