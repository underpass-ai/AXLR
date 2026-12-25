package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// callChunk is an answer that makes one call.
func callChunk(t *testing.T, id, name string, arguments any) string {
	t.Helper()
	encoded, err := json.Marshal(arguments)
	if err != nil {
		t.Fatal(err)
	}
	chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": string(encoded)}}}}, "finish_reason": "tool_calls"}}})
	return string(chunk)
}

// A local model wrote a 17,650-character page without its mode and had to
// write it all again (issue #325). Now it sends the mode alone: the page on
// disk is the one it wrote first, byte for byte, it was written once, and
// the console never sent it back a second time.
func TestExecCorrectsARefusedWriteWithoutItsPayload(t *testing.T) {
	document := strings.Repeat("<p>café & \"ñ\"</p>\n\t", 900)
	refused := map[string]any{"why": "The person asked for the page.", "path": "page.html", "content": document}
	fix := func(id, of string, set map[string]any) string {
		return callChunk(t, id, "axlr_correct_call", map[string]any{"call_id": of, "set": set})
	}
	const existing = "already here"
	for name, tc := range map[string]struct {
		answers   []string
		existing  bool
		noApprove bool
		code      int
		disk      string
		corrects  int
		says      string
	}{
		"the mode alone": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "create"})}, code: execCompleted, disk: document, corrects: 1,
		},
		"a wrong value, then the right one": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "overwrite"}), fix("w3", "w2", map[string]any{"mode": "create"})}, code: execCompleted, disk: document, corrects: 2,
		},
		"an existing file is not overwritten": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "create"})}, existing: true, code: execCompleted, disk: existing, corrects: 1,
		},
		"replace still needs the hash": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "replace"})}, existing: true, code: execCompleted, disk: existing, corrects: 1, says: "expected_sha256",
		},
		"a replayed correction": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "create"}), fix("w3", "w1", map[string]any{"mode": "create"})}, code: execCompleted, disk: document, corrects: 1, says: "already corrected",
		},
		"another session's call": {
			answers: []string{fix("w2", "elsewhere", map[string]any{"mode": "create"})}, code: execCompleted, says: "no call elsewhere",
		},
		"the approval is still asked": {
			answers: []string{fix("w2", "w1", map[string]any{"mode": "create"})}, noApprove: true, code: execNeedsDecision, corrects: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			env, workspace := cliEnv(t), t.TempDir()
			path := filepath.Join(workspace, "page.html")
			if tc.existing {
				if err := os.WriteFile(path, []byte(existing), 0600); err != nil {
					t.Fatal(err)
				}
			}
			chunks := append(append([]string{callChunk(t, "w1", "local_write", refused)}, tc.answers...), answerChunk)
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			var bodies []string
			http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				data, _ := io.ReadAll(r.Body)
				bodies = append(bodies, string(data))
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: " + chunks[min(len(bodies), len(chunks))-1] + "\n\ndata: [DONE]\n\n")), Header: make(http.Header)}, nil
			})
			args := []string{"--root", workspace, "--model", "test/model", "--exec", "write the page", "--json"}
			if !tc.noApprove {
				args = append(args, "--approve", "local")
			}
			code, stdout, stderr := execRun(t, env, args...)
			if code != tc.code {
				t.Fatalf("code=%d stderr=%s", code, stderr)
			}
			disk, _ := os.ReadFile(path)
			if string(disk) != tc.disk {
				t.Fatalf("%d bytes on disk, want %d", len(disk), len(tc.disk))
			}
			if len(bodies) < 2 || !strings.Contains(bodies[1], "axlr_correct_call {") || !strings.Contains(bodies[1], `mode: one of`) {
				t.Fatal("the refusal does not say how to correct the call")
			}
			last := bodies[len(bodies)-1]
			if copies := strings.Count(last, "café") / 900; copies != 1 {
				t.Fatalf("the page is in the last request %d times", copies)
			}
			if !strings.Contains(last, tc.says) {
				t.Fatalf("the model was not told %q", tc.says)
			}
			corrects := 0
			for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
				var event execEvent
				if err := json.Unmarshal([]byte(line), &event); err != nil {
					t.Fatal(err)
				}
				if event.Corrects != "" {
					if event.Type != "tool.requested" || event.Tool != "local_write" {
						t.Fatalf("event %+v", event)
					}
					corrects++
				}
			}
			if tc.noApprove {
				// The run that decides is another process: it reads the
				// correction beside the session, and does not send the page
				// a second time either.
				session := strings.TrimSpace(strings.TrimPrefix(strings.Split(stderr[strings.Index(stderr, "axlr-tui: session "):], "\n")[0], "axlr-tui: session "))
				code, _, stderr := execRun(t, env, "--root", workspace, "--session", session, "--decide", "approve")
				disk, _ := os.ReadFile(path)
				if code != execCompleted || string(disk) != document {
					t.Fatalf("code=%d, %d bytes on disk: %s", code, len(disk), stderr)
				}
				if copies := strings.Count(bodies[len(bodies)-1], "café") / 900; copies != 1 {
					t.Fatalf("the page is in the deciding run's request %d times", copies)
				}
			}
			if corrects != tc.corrects {
				t.Fatalf("%d corrected calls in the events, want %d", corrects, tc.corrects)
			}
		})
	}
}
