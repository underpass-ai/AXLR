//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/underpass-ai/AXLR/tui/application"
)

// TestMain lets the test binary play KMP and MADE for the service under test.
func TestMain(m *testing.M) {
	if os.Getenv("AXLR_FAKE_ENGINE") == "1" {
		server := mcp.NewServer(&mcp.Implementation{Name: "fake-engine", Version: "1.0.0"}, nil)
		mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{}, nil, nil
		})
		_ = server.Run(context.Background(), &mcp.StdioTransport{})
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// titlingModel is an OpenAI-compatible server whose model sets the
// session's title once per prompt, with axlr_session, and then answers.
type titlingModel struct {
	mu      sync.Mutex
	systems []string
	results []string
}

func (m *titlingModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	last := request.Messages[len(request.Messages)-1]
	m.mu.Lock()
	m.systems = append(m.systems, fmt.Sprint(request.Messages[0].Content))
	if last.Role == "tool" {
		m.results = append(m.results, fmt.Sprint(last.Content))
	}
	m.mu.Unlock()
	delta, finish := `{"role":"assistant","content":"done"}`, "stop"
	if last.Role != "tool" {
		delta, finish = `{"role":"assistant","tool_calls":[{"index":0,"id":"call-`+fmt.Sprint(len(request.Messages))+`","type":"function","function":{"name":"axlr_session","arguments":"{\"title\":\"Set by the model\"}"}}]}`, "tool_calls"
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", delta, finish)
}

func (m *titlingModel) seen() (systems, results []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.systems...), append([]string(nil), m.results...)
}

// The service's model reads and sets its session's title as the console's
// does. Until 25 December 2026 axlr_session answered "session labels are
// unavailable" there, and the prompt did not mention titles.
func TestTheServicesModelTitlesItsSession(t *testing.T) {
	model := &titlingModel{}
	provider := httptest.NewServer(model)
	defer provider.Close()
	path := serveConfig(t, `{"exec_sandbox":{"mode":"off"},"local_models":[{"id":"test/model","url":"`+provider.URL+`/v1","model":"m","context_tokens":131072}]}`)
	dir := filepath.Dir(path)
	engine := filepath.Join(dir, "engine.sh")
	if err := os.WriteFile(engine, []byte("#!/bin/sh\nAXLR_FAKE_ENGINE=1 exec '"+os.Args[0]+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	config["api_listen"] = address
	for _, name := range []string{"kmp", "made"} {
		config[name].(map[string]any)["command"] = engine
	}
	data, _ = json.Marshal(config)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	certificate, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(certificate.Certificate[0])
	policy, err := os.ReadFile(filepath.Join(dir, "principals.json"))
	if err != nil {
		t.Fatal(err)
	}
	policy = bytes.ReplaceAll(policy, []byte(strings.Repeat("ab", 32)), []byte(hex.EncodeToString(fingerprint[:])))
	if err := os.WriteFile(filepath.Join(dir, "principals.json"), policy, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr bytes.Buffer
	ended := make(chan int, 1)
	go func() { ended <- run(ctx, []string{"--config", path}, &stdout, &stderr) }()
	defer func() {
		cancel()
		if code := <-ended; code != 0 || t.Failed() {
			t.Errorf("code %d:\n%s", code, stderr.String())
		}
	}()
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, Certificates: []tls.Certificate{certificate}}}} // #nosec G402 -- the test's own server.
	defer client.CloseIdleConnections()
	keys := 0
	ask := func(method, route, body string) (map[string]any, error) {
		request, err := http.NewRequest(method, "https://"+address+route, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		keys++
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", fmt.Sprintf("session-labels-%08d", keys))
		response, err := client.Do(request)
		if err != nil {
			return nil, err
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			return nil, err
		}
		if response.StatusCode >= 300 {
			return nil, fmt.Errorf("%s %s: %d %s", method, route, response.StatusCode, data)
		}
		var answer map[string]any
		return answer, json.Unmarshal(data, &answer)
	}
	must := func(method, route, body string) map[string]any {
		t.Helper()
		answer, err := ask(method, route, body)
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err = ask("GET", "/v1/sessions", ""); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	prompt := func(id string, turns int) {
		t.Helper()
		revision := must("GET", "/v1/sessions/"+id, "")["revision"]
		_, before := model.seen()
		must("POST", "/v1/sessions/"+id+"/turns", fmt.Sprintf(`{"prompt":"prompt %d","expected_revision":%v}`, turns, revision))
		for {
			state := must("GET", "/v1/sessions/"+id, "")
			if _, results := model.seen(); state["status"] == "complete" && len(results) > len(before) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("turn %d did not complete: %v", turns, state)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	title := func(id string) any {
		t.Helper()
		for _, listed := range must("GET", "/v1/sessions", "")["sessions"].([]any) {
			if session := listed.(map[string]any); session["id"] == id {
				return session["title"]
			}
		}
		t.Fatalf("session %s is not listed", id)
		return nil
	}

	byModel := must("POST", "/v1/sessions", `{"model":"test/model"}`)["id"].(string)
	byPerson := must("POST", "/v1/sessions", `{"model":"test/model"}`)["id"].(string)
	must("PATCH", "/v1/sessions/"+byPerson, `{"title":"Set by a person","expected_revision":1}`)
	for turn := 1; turn <= 2; turn++ {
		prompt(byModel, turn)
		if turn == 1 && title(byModel) != "prompt 1" {
			t.Errorf("the title after one prompt is %v", title(byModel))
		}
		prompt(byPerson, turn)
	}
	systems, results := model.seen()
	if !strings.Contains(systems[0], strings.TrimSpace(application.SessionTitleGuidance)) {
		t.Errorf("the prompt does not say how the session is titled")
	}
	if joined := strings.Join(results, "\n"); strings.Contains(joined, "unavailable") || !strings.Contains(joined, `"user_prompt_count":2`) {
		t.Errorf("axlr_session answered %s", joined)
	}
	if got := title(byModel); got != "Set by the model" {
		t.Errorf("the model's title is %v", got)
	}
	if got := title(byPerson); got != "Set by a person" {
		t.Errorf("a person's title became %v", got)
	}
}
