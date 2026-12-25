package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// serveConfig writes a complete service configuration whose engines are
// never reached: the manager connects on first use.
func serveConfig(t *testing.T, settings string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "axlr-serve-test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certificate := write("tls.crt", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	policy, _ := json.Marshal(map[string]any{"version": 1, "entries": []any{map[string]any{"certificate_sha256": strings.Repeat("ab", 32), "principal_id": "bot", "roles": []string{"session_client"}}}})
	workspace := filepath.Join(dir, "workspace")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	engine := func(port string) map[string]string {
		return map[string]string{"endpoint": "127.0.0.1:" + port, "server_name": "engine.test", "tls_dir": dir, "command": filepath.Join(dir, "missing-engine")}
	}
	config := map[string]any{
		"api_listen": "127.0.0.1:0", "probe_listen": "127.0.0.1:0", "workspace": workspace, "state_dir": filepath.Join(dir, "state"),
		"server_cert_file": certificate, "server_key_file": write("tls.key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private})), "client_ca_file": certificate,
		"principals_file": write("principals.json", policy), "model_api_key_file": write("model-key", []byte("test-key\n")),
		"kmp": engine("1"), "made": engine("2"),
	}
	if settings != "" {
		config["settings_file"] = write("settings.json", []byte(settings))
	}
	data, _ := json.Marshal(config)
	return write("service.json", data)
}

// runUntilLive runs the service on the configuration at path, stops it once
// its liveness probe answers, and returns its exit code and stderr. Stopped
// after a fixed 500 ms, it had not always started: on 25 December 2026 that
// failed the release of v0.21.0 on a slow macOS runner.
func runUntilLive(t *testing.T, path string) (int, string) {
	t.Helper()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	probe := free.Addr().String()
	free.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	config["probe_listen"] = probe
	data, _ = json.Marshal(config)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	live := make(chan bool, 1)
	go func() {
		defer cancel()
		client := &http.Client{Timeout: 5 * time.Second}
		defer client.CloseIdleConnections()
		for ctx.Err() == nil {
			if response, err := client.Get("http://" + probe + "/livez"); err == nil {
				response.Body.Close()
				live <- true
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		live <- false
	}()
	var stdout, stderr bytes.Buffer
	code := run(ctx, []string{"--config", path}, &stdout, &stderr)
	cancel()
	if !<-live {
		t.Fatalf("the service did not start, code %d:\n%s", code, stderr.String())
	}
	return code, stderr.String()
}

// The service composes the console's loop and starts: with the defaults,
// and with a settings file that names a remote OpenAI-compatible model by
// its key variable, the way Grok is reached without OpenRouter.
func TestRunComposesTheLoopAndStarts(t *testing.T) {
	t.Setenv("XAI_API_KEY", "xai-never-print")
	for name, settings := range map[string]string{
		"defaults": "",
		"settings": `{"exec_sandbox":{"mode":"off"},"forged_tools":false,"max_session_usd":1,"local_models":[{"id":"xai/grok","url":"https://api.x.ai/v1","model":"grok-4","api_key_env":"XAI_API_KEY","context_tokens":131072}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := serveConfig(t, settings)
			code, output := runUntilLive(t, path)
			t.Log(output)
			for _, failure := range []string{"invalid", "unavailable:", "state unavailable", "workspace unavailable", "provider unavailable", "exec sandbox:", "xai-never-print"} {
				if strings.Contains(output, failure) {
					t.Fatalf("stderr has %q:\n%s", failure, output)
				}
			}
			if code != 0 {
				t.Fatalf("code %d:\n%s", code, output)
			}
		})
	}
}

// A listener that cannot open says why: on 25 December 2026 a busy port read
// "listener stopped" and nothing more.
func TestRunSaysWhyTheListenerStopped(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	path := serveConfig(t, "")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	config["api_listen"] = busy.Addr().String()
	data, _ = json.Marshal(config)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	if code := run(ctx, []string{"--config", path}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "axlr-serve: listener stopped: ") || !strings.Contains(stderr.String(), busy.Addr().String()) {
		t.Fatalf("code %d:\n%s", code, stderr.String())
	}
}

// Jev on without its provider's key, or with a model it cannot ask for,
// leaves Jev off with one notice and the service starts: many unattended
// services can share one settings file. Through OpenRouter, Jev takes the
// service's model key, so it is on and nothing is said.
func TestRunStartsWithJevOffWhenItCannotBeAsked(t *testing.T) {
	t.Setenv("TYPESAFE_API_KEY", "")
	t.Setenv("OPENROUTER_API_KEY", "")
	for name, tc := range map[string]struct{ jev, notice string }{
		"typesafe without its key": {`{"final_check":true,"provider":"typesafe"}`, "Jev is off: no API key for Jev: TYPESAFE_API_KEY is not set"},
		"an alias":                 {`{"tool":true,"model":"jev-latest"}`, "Jev is off: jev.model must be a pinned version such as jev-1.14"},
		"openrouter":               {`{"tool":true,"final_check":true}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := serveConfig(t, `{"exec_sandbox":{"mode":"off"},"jev":`+tc.jev+`}`)
			code, output := runUntilLive(t, path)
			if code != 0 || strings.Contains(output, "test-key") {
				t.Fatalf("code %d:\n%s", code, output)
			}
			if tc.notice == "" {
				if strings.Contains(output, "Jev is off") {
					t.Fatalf("Jev through OpenRouter is off:\n%s", output)
				}
				return
			}
			if strings.Count(output, "Jev is off") != 1 || !strings.Contains(output, "axlr-serve: "+tc.notice) {
				t.Fatalf("notice %q not said once:\n%s", tc.notice, output)
			}
		})
	}
}

// A settings file the configuration names must exist.
func TestRunRefusesAMissingSettingsFile(t *testing.T) {
	path := serveConfig(t, "{}")
	data, _ := os.ReadFile(path)
	var config map[string]any
	_ = json.Unmarshal(data, &config)
	_ = os.Remove(config["settings_file"].(string))
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--config", path}, &stdout, &stderr); code == 0 || !strings.Contains(stderr.String(), "settings unavailable") {
		t.Fatalf("code %d: %s", code, &stderr)
	}
}
