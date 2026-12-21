package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

// JudgementPort asks an external judgement model (TypeSafe Jev) one typed
// question about a state it is given. It never sees the session: only the
// state and the question sent.
type JudgementPort interface {
	Judge(context.Context, JudgementQuestion) (JudgementVerdict, error)
}

// JudgementQuestion is a yes/no question when Options is empty, otherwise a
// choice among Options.
type JudgementQuestion struct {
	State    string
	Question string
	Options  []string
}

// Limits keep one judgement inside one TypeSafe request (24k estimated
// tokens at 1.5 bytes per token) with room for the question.
const (
	MaxJudgementStateBytes    = 24 << 10
	MaxJudgementQuestionBytes = 2000
	MaxJudgementOptions       = 16
	MaxJudgementOptionBytes   = 200
)

func (q JudgementQuestion) Validate() error {
	if strings.TrimSpace(q.State) == "" || len(q.State) > MaxJudgementStateBytes || !utf8.ValidString(q.State) {
		return fmt.Errorf("state must be 1 to %d bytes of text", MaxJudgementStateBytes)
	}
	if strings.TrimSpace(q.Question) == "" || len(q.Question) > MaxJudgementQuestionBytes || !utf8.ValidString(q.Question) {
		return fmt.Errorf("question must be 1 to %d bytes of text", MaxJudgementQuestionBytes)
	}
	if len(q.Options) == 1 || len(q.Options) > MaxJudgementOptions {
		return fmt.Errorf("options must be omitted for a yes/no question or list 2 to %d choices", MaxJudgementOptions)
	}
	seen := map[string]bool{}
	for _, option := range q.Options {
		if strings.TrimSpace(option) == "" || len(option) > MaxJudgementOptionBytes || !utf8.ValidString(option) {
			return fmt.Errorf("each option must be 1 to %d bytes of text", MaxJudgementOptionBytes)
		}
		if seen[option] {
			return errors.New("options must be distinct")
		}
		seen[option] = true
	}
	return nil
}

// JudgementVerdict is Jev's answer: Yes is the probability of yes for a
// yes/no question; Choice, Probabilities and Confidence answer a choice.
type JudgementVerdict struct {
	Model         string             `json:"model"`
	Yes           *float64           `json:"yes,omitempty"`
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	Confidence    *float64           `json:"confidence,omitempty"`
	// Cost is the dollars the provider reported it billed for the call,
	// nil when it reported none; it goes to the receipt, never to the
	// model, so axlr_judge's result does not carry it. A port that fails
	// after the provider answered may still report it.
	Cost *float64 `json:"-"`
}

// Judge enables TypeSafe Jev in a console. Tool offers axlr_judge to the
// model; FinalCheck asks Jev, when the model ends a request with a final
// answer, whether that answer completes it, and below Threshold returns the
// verdict to the model once. Decisions selects how the final check is
// asked (judge_policy_v2.go); the console hands the same policy to the
// settlement (SessionCeremony.Decisions).
type Judge struct {
	Port       JudgementPort
	Tool       bool
	FinalCheck bool
	Threshold  float64
	Decisions  JudgeDecisions
}

// Jev answers off this machine, through OpenRouter or at TypeSafe: a
// session whose routing
// keeps its requests on the host is neither offered axlr_judge nor
// checked (finalCheckBlocked) nor settled by Jev
// (Session.KeepsRequestsOnHost).
func (j *Judge) offersTool(s domain.Session) bool {
	return j != nil && j.Port != nil && j.Tool && !s.KeepsRequestsOnHost() && j.Refused() == nil
}

// Refused is the lasting refusal that stopped Jev in this console, nil
// while it answers (GuardedJudgement).
func (j *Judge) Refused() *JudgeRefusal {
	if j == nil {
		return nil
	}
	if guard, ok := j.Port.(*GuardedJudgement); ok {
		return guard.Refused()
	}
	return nil
}

func (j *Judge) toolPort(s domain.Session) JudgementPort {
	if !j.offersTool(s) {
		return nil
	}
	return j.Port
}

func hasTool(tools []root.ToolDefinition, name root.ToolName) bool {
	for _, tool := range tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func withoutTool(tools []root.ToolDefinition, name root.ToolName) []root.ToolDefinition {
	out := tools[:0:0]
	for _, tool := range tools {
		if tool.Name != name {
			out = append(out, tool)
		}
	}
	return out
}

// hostJudge is axlr_judge: it validates the model's question, asks Jev and
// returns the verdict as the tool result.
func hostJudge(ctx context.Context, port JudgementPort, arguments root.JSONValue) (JudgementVerdict, error) {
	var input struct {
		State    string   `json:"state"`
		Question string   `json:"question"`
		Options  []string `json:"options"`
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return JudgementVerdict{}, errors.New("axlr_judge takes state, question and optional options")
	}
	question := JudgementQuestion{State: input.State, Question: input.Question, Options: input.Options}
	if err := question.Validate(); err != nil {
		return JudgementVerdict{}, err
	}
	verdict, err := port.Judge(ctx, question)
	if err != nil {
		return JudgementVerdict{}, fmt.Errorf("Jev did not answer: %w", err)
	}
	return verdict, nil
}
