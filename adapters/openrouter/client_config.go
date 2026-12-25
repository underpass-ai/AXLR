package openrouter

import (
	"net/http"
	"time"
)

type ClientConfig struct {
	APIKey     string
	HTTPClient *http.Client
	// Endpoint is the absolute URL of an OpenAI-compatible chat completions
	// endpoint. Empty uses OpenRouter. A loopback endpoint (localhost,
	// 127.0.0.0/8 or ::1) needs no API key.
	Endpoint string
	// Thinking false asks a local server's chat template to turn the
	// model's thinking off; nil leaves the server's default.
	Thinking *bool
	// MaxTokens limits every reply of an endpoint other than OpenRouter,
	// whose models take theirs from Models; zero sends no limit.
	MaxTokens int
	// Models are request options by the exact model id a request names, so
	// an id with a :nitro suffix is another entry. Only OpenRouter receives
	// them: a client for another endpoint sends none.
	Models map[string]ModelOptions
	// StreamInactivityTimeout limits the wait for headers or the next SSE data event.
	// Zero uses the one-minute default.
	StreamInactivityTimeout time.Duration
	// StreamMaxDuration limits total stream time, even while data keeps arriving,
	// and the whole request of Complete. Zero uses the five-minute default.
	StreamMaxDuration time.Duration
}
