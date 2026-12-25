package openrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/underpass-ai/AXLR/adapters/provider"
	"github.com/underpass-ai/AXLR/domain"
)

const endpoint = "https://openrouter.ai/api/v1/chat/completions"

type Client struct {
	apiKey                  string
	endpoint                string
	provider                string
	thinking                *bool
	maxTokens               int
	models                  map[string]ModelOptions
	http                    http.Client
	streamInactivityTimeout time.Duration
	streamMaxDuration       time.Duration
	afterFunc               afterFunc
}

// defaultStreamInactivityTimeout lets a stream send nothing for as long as
// it may last: until 22 October 2026 it was one minute, and Claude Haiku
// 5.5, silent for a minute before a large write, was cut on every attempt
// (issue #167). A model's stream_idle_seconds lowers it.
const defaultStreamInactivityTimeout = 5 * time.Minute
const defaultStreamMaxDuration = 5 * time.Minute

func New(config ClientConfig) (*Client, error) {
	target, provider := endpoint, providerName
	if config.Endpoint != "" {
		if err := validateEndpoint(config.Endpoint); err != nil {
			return nil, err
		}
		target, provider = config.Endpoint, endpointName(config.Endpoint)
	}
	if strings.ContainsAny(config.APIKey, "\r\n") {
		return nil, errors.New(provider + " API key is invalid")
	}
	if strings.TrimSpace(config.APIKey) == "" && (config.Endpoint == "" || !IsLoopbackEndpoint(config.Endpoint)) {
		return nil, errors.New(provider + " API key is required")
	}
	if config.StreamInactivityTimeout < 0 {
		return nil, errors.New("OpenRouter stream inactivity timeout must not be negative")
	}
	if config.MaxTokens < 0 {
		return nil, errors.New(provider + " max_tokens must not be negative")
	}
	if config.StreamMaxDuration < 0 {
		return nil, errors.New("OpenRouter stream maximum duration must not be negative")
	}
	streamInactivityTimeout := config.StreamInactivityTimeout
	if streamInactivityTimeout == 0 {
		streamInactivityTimeout = defaultStreamInactivityTimeout
	}
	streamMaxDuration := config.StreamMaxDuration
	if streamMaxDuration == 0 {
		streamMaxDuration = defaultStreamMaxDuration
	}
	models, err := copyModelOptions(config.Models)
	if err != nil {
		return nil, err
	}
	client := http.Client{}
	if config.HTTPClient != nil {
		client = *config.HTTPClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{apiKey: strings.TrimSpace(config.APIKey), endpoint: target, provider: provider, thinking: config.Thinking, maxTokens: config.MaxTokens, models: models, http: client, streamInactivityTimeout: streamInactivityTimeout, streamMaxDuration: streamMaxDuration, afterFunc: realAfterFunc}, nil
}

func (c *Client) Complete(ctx context.Context, req domain.CompletionRequest) (domain.CompletionResult, error) {
	if err := ctx.Err(); err != nil {
		return domain.CompletionResult{}, err
	}
	wire, err := mapRequest(req)
	if err != nil {
		return domain.CompletionResult{}, err
	}
	c.template(&wire)
	body, err := json.Marshal(c.body(wire))
	if err != nil {
		return domain.CompletionResult{}, errors.New("could not encode OpenRouter request")
	}
	// A whole reply has no events to time, so the stream's maximum duration
	// bounds the request and its body: a server that accepts the request and
	// never answers does not hold the turn until the person cancels.
	requestCtx, cancel := context.WithTimeoutCause(ctx, c.streamMaxDuration, NewStreamTimeoutError(c.provider, true))
	defer cancel()
	failure := func(err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var timeout *StreamTimeoutError
		if errors.As(context.Cause(requestCtx), &timeout) {
			return timeout
		}
		return err
	}
	httpReq, err := http.NewRequestWithContext(requestCtx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return domain.CompletionResult{}, errors.New("could not create OpenRouter request")
	}
	c.authorize(httpReq)
	httpReq.Header.Set("Content-Type", "application/json")
	httpResp, err := c.http.Do(httpReq)
	if err != nil {
		return domain.CompletionResult{RequestBytes: len(body)}, failure(&TransportError{Cause: err, Provider: c.provider})
	}
	var closeOnce sync.Once
	closeBody := func() { closeOnce.Do(func() { _ = httpResp.Body.Close() }) }
	stop := context.AfterFunc(requestCtx, closeBody)
	defer func() { stop(); closeBody() }()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return domain.CompletionResult{RequestBytes: len(body)}, c.providerError(httpResp.StatusCode, provider.ErrorResponseMessage(httpResp.Body))
	}
	data, err := io.ReadAll(io.LimitReader(httpResp.Body, maxResponseBytes+1))
	if err != nil {
		return domain.CompletionResult{RequestBytes: len(body)}, failure(&TransportError{Cause: err, Provider: c.provider})
	}
	if len(data) > maxResponseBytes {
		return domain.CompletionResult{RequestBytes: len(body)}, errors.New("OpenRouter response exceeds 8 MiB")
	}
	var reply responseDTO
	if err := json.Unmarshal(data, &reply); err != nil {
		return domain.CompletionResult{RequestBytes: len(body)}, errors.New("malformed OpenRouter response")
	}
	if status, message, ok := provider.ErrorBody(reply.Error); ok {
		return domain.CompletionResult{RequestBytes: len(body)}, c.providerError(status, message)
	}
	result, err := mapResponse(reply)
	if err != nil {
		return domain.CompletionResult{RequestBytes: len(body)}, err
	}
	result.RequestBytes = len(body)
	return result, nil
}

// body is what the request encodes: for OpenRouter, with the options
// configured for the model and marked for the prompt cache when the model
// supports it; the wire request otherwise. Complete and Stream both encode
// through it.
func (c *Client) body(wire requestDTO) any {
	openRouter := c.endpoint == endpoint
	if openRouter {
		wire.ModelOptions = c.models[wire.Model]
	} else {
		wire.MaxTokens = c.maxTokens
	}
	return promptCacheBody(wire, openRouter)
}

// authorize sets the bearer header only when a key is configured: a loopback
// server without authentication receives no Authorization header at all.
func (c *Client) authorize(req *http.Request) {
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
}

// providerError classifies status and keeps the provider's message, without
// the client's key.
func (c *Client) providerError(status int, message string) *ProviderError {
	err := classifyProviderError(status)
	err.Message = message
	if c.provider != providerName {
		err.Provider = c.provider
	}
	return err.WithoutKey(c.apiKey)
}

// template asks the chat template to turn thinking off when configured.
func (c *Client) template(wire *requestDTO) {
	if c.thinking != nil && !*c.thinking {
		wire.ChatTemplateKwargs = map[string]any{"enable_thinking": false}
	}
}
