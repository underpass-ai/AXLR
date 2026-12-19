// Package typesafe is the TypeSafe Jev judgement adapter: one typed question
// about a state, answered with probabilities, through OpenRouter (the
// default) or TypeSafe's own API, which take the same request. It mirrors
// KMP's client: a pinned model, a bounded body, no redirects and at most two
// retries on 429.
package typesafe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/underpass-ai/AXLR/tui/application"
)

// ErrMissingKey is a provider's key absent or unusable: Jev stays off.
var ErrMissingKey = errors.New("no API key for Jev")

const (
	maxBodyBytes  = 256 << 10
	maxRetries    = 2
	maxRetryWait  = 5 * time.Second
	questionKey   = "q"
	defaultTimout = 20 * time.Second
)

var pinnedModel = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// Config is one client. Provider is jev.provider (empty is OpenRouter);
// APIKey is that provider's key; Model is sent as written, the provider's
// default when empty.
type Config struct {
	Provider string
	APIKey   string
	Model    string
	Timeout  time.Duration
	// Endpoint and HTTPClient exist for tests; empty means the provider's
	// API and a client without redirects.
	Endpoint   string
	HTTPClient *http.Client
}

type Client struct {
	provider             Provider
	key, model, endpoint string
	http                 http.Client
}

var _ application.JudgementPort = (*Client)(nil)

func New(config Config) (*Client, error) {
	provider, err := LookupProvider(config.Provider)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(config.APIKey)
	if key == "" || strings.ContainsAny(key, "\r\n") {
		return nil, fmt.Errorf("%w: %s is not set", ErrMissingKey, provider.KeyVariable)
	}
	model := config.Model
	if model == "" {
		model = provider.DefaultModel
	}
	if !pinnedModel.MatchString(model) || strings.HasSuffix(model, "-latest") {
		return nil, fmt.Errorf("jev.model must be a pinned version such as %s", provider.DefaultModel)
	}
	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultTimout
	}
	if timeout < time.Second || timeout > time.Minute {
		return nil, errors.New("jev.timeout_ms must be between 1000 and 60000")
	}
	endpoint := config.Endpoint
	if endpoint == "" {
		endpoint = provider.Endpoint
	}
	client := http.Client{}
	if config.HTTPClient != nil {
		client = *config.HTTPClient
	}
	client.Timeout = timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{provider: provider, key: key, model: model, endpoint: endpoint, http: client}, nil
}

func (c *Client) Judge(ctx context.Context, question application.JudgementQuestion) (application.JudgementVerdict, error) {
	if err := question.Validate(); err != nil {
		return application.JudgementVerdict{}, err
	}
	typed := map[string]any{"type": "noul", "instructions": question.Question}
	if len(question.Options) > 0 {
		criteria := make(map[string]any, len(question.Options))
		for _, option := range question.Options {
			criteria[option] = nil
		}
		typed = map[string]any{"type": "choice", "instructions": question.Question, "criteria": criteria}
	}
	body, err := json.Marshal(map[string]any{"state": question.State, "model": c.model, "questions": map[string]any{questionKey: typed}})
	if err != nil || len(body) > maxBodyBytes {
		return application.JudgementVerdict{}, errors.New("Jev request is too large")
	}
	data, err := c.post(ctx, body)
	if err != nil {
		return application.JudgementVerdict{}, err
	}
	return c.verdict(data, question)
}

func (c *Client) post(ctx context.Context, body []byte) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, errors.New("could not create the Jev request")
		}
		req.Header.Set("Authorization", "Bearer "+c.key)
		req.Header.Set("Content-Type", "application/json")
		name := c.provider.Display
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New(name + " transport failure")
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
		_ = resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries:
			wait := time.Second
			if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds >= 0 {
				wait = min(time.Duration(seconds)*time.Second, maxRetryWait)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			// A refusal of the key or the credits holds: the console stops
			// asking (application.GuardedJudgement, issue #298).
			return nil, &application.JudgeRefusal{Status: resp.StatusCode, Message: fmt.Sprintf("%s rejected the API key (HTTP %d)", name, resp.StatusCode)}
		case resp.StatusCode == http.StatusPaymentRequired:
			message := name + " refused: no API credits (HTTP 402)"
			if detail := refusalDetail(data); detail != "" {
				message += ": " + detail
			}
			return nil, &application.JudgeRefusal{Status: resp.StatusCode, Message: message}
		case resp.StatusCode == http.StatusTooManyRequests:
			return nil, errors.New(name + " rate limit persisted after retries")
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			// The provider's reason fails this judgement and names it.
			message := fmt.Sprintf("%s HTTP %d", name, resp.StatusCode)
			detail := refusalDetail(data)
			if detail != "" {
				message += ": " + detail
			}
			if c.servesNot(resp.StatusCode, detail) {
				// A model OpenRouter does not serve, such as TypeSafe's
				// jev-1.13.0 from a file written before jev.provider,
				// holds like a refused key: the console says so once and
				// stops asking, instead of failing every check unseen.
				return nil, &application.JudgeRefusal{Status: resp.StatusCode, Message: message}
			}
			return nil, errors.New(message)
		case readErr != nil:
			return nil, errors.New(name + " transport failure")
		case len(data) > maxBodyBytes:
			return nil, errors.New(name + " response exceeds 256 KiB")
		}
		return data, nil
	}
}

func (c *Client) verdict(data []byte, question application.JudgementQuestion) (application.JudgementVerdict, error) {
	var wire struct {
		Model   string                     `json:"model"`
		Answers map[string]json.RawMessage `json:"answers"`
		Usage   struct {
			Cost *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return application.JudgementVerdict{}, errors.New("invalid " + c.provider.Display + " response")
	}
	// A request that was answered was billed, whatever the answer: its
	// cost goes with a refused answer too, for the receipt (issue #318).
	cost := c.cost(wire.Usage.Cost)
	fail := func(err error) (application.JudgementVerdict, error) {
		return application.JudgementVerdict{Cost: cost}, err
	}
	if !c.provider.answeredBy(wire.Model, c.model) {
		return fail(fmt.Errorf("%s answered with model %q, not the configured %q", c.provider.Display, bounded(wire.Model), c.model))
	}
	raw, ok := wire.Answers[questionKey]
	if !ok || len(wire.Answers) != 1 {
		return fail(errors.New("TypeSafe answers do not match the question sent"))
	}
	var answer struct {
		Type          string              `json:"type"`
		Noul          *float64            `json:"noul"`
		Choice        string              `json:"choice"`
		Probabilities map[string]*float64 `json:"probabilities"`
		Confidence    *float64            `json:"confidence"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return fail(errors.New("invalid TypeSafe answer"))
	}
	// The verdict names the model as configured, which the check above
	// matched: the axlr-v2 validation compares it with the pinned id, and
	// OpenRouter's snapshot id would not equal it.
	verdict := application.JudgementVerdict{Model: c.model, Cost: cost}
	if len(question.Options) == 0 {
		if answer.Type != "noul" || !probability(answer.Noul) {
			return fail(errors.New("TypeSafe returned an invalid yes/no answer"))
		}
		verdict.Yes = answer.Noul
		return verdict, nil
	}
	if answer.Type != "choice" || !probability(answer.Confidence) || len(answer.Probabilities) != len(question.Options) {
		return fail(errors.New("TypeSafe returned an invalid choice answer"))
	}
	// A null probability is no probability: decoded into a float64 it
	// would read as 0 and pass for an answer.
	probabilities := make(map[string]float64, len(question.Options))
	offered := false
	for _, option := range question.Options {
		p, ok := answer.Probabilities[option]
		if !ok || !probability(p) {
			return fail(errors.New("TypeSafe probabilities do not cover the options offered"))
		}
		probabilities[option] = *p
		offered = offered || option == answer.Choice
	}
	if !offered {
		return fail(errors.New("TypeSafe chose an option that was not offered"))
	}
	verdict.Choice, verdict.Probabilities, verdict.Confidence = answer.Choice, probabilities, answer.Confidence
	return verdict, nil
}

// cost is the dollars OpenRouter reports it billed for a request, in the
// answer's usage.cost; nil when it reports none. TypeSafe's own API
// reports tokens only, so its calls have no known cost, which is not a
// cost of zero.
func (c *Client) cost(reported *float64) *float64 {
	if c.provider.Name != ProviderOpenRouter || reported == nil || math.IsNaN(*reported) || math.IsInf(*reported, 0) || *reported < 0 {
		return nil
	}
	cost := *reported
	return &cost
}

func probability(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && *p >= 0 && *p <= 1
}

// servesNot reports an OpenRouter client error that names the model asked,
// which OpenRouter gives for an id it does not route. The status it uses
// is not pinned here: any 4xx but a timeout or a rate limit, with the
// model in its message. TypeSafe's own errors are left as they were.
func (c *Client) servesNot(status int, detail string) bool {
	return c.provider.Name == ProviderOpenRouter && status >= 400 && status < 500 &&
		status != http.StatusRequestTimeout && status != http.StatusTooManyRequests &&
		strings.Contains(detail, c.model)
}

// refusalDetail is the message the provider gave with a refusal, on one
// line and bounded: TypeSafe's {"detail":{"message":"…"}} or
// {"detail":"…"}, OpenRouter's {"error":{"message":"…"}}.
func refusalDetail(data []byte) string {
	var body struct {
		Detail json.RawMessage `json:"detail"`
		Error  json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &body) != nil {
		return ""
	}
	raw := body.Detail
	if len(raw) == 0 {
		raw = body.Error
	}
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var detail struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &detail) != nil {
			return ""
		}
		text = detail.Message
	}
	return bounded(text)
}

// bounded is text from the provider on one line, at most 200 runes.
func bounded(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 200 {
		text = string(runes[:200]) + "…"
	}
	return text
}
