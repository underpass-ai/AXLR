package compose

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/adapters/typesafe"
	"github.com/underpass-ai/AXLR/tui/application"
)

// Jev is the judge a launch connected and how: Judge is nil when Jev is
// off. Provider is the route the settings chose, with its key variable and
// default model; Key is the key used, for the launch to redact. Notice says
// why Jev is off although a switch is on: a missing key or a model the
// settings cannot ask for. It never stops the launch, since many unattended
// consoles can share one settings file.
type Jev struct {
	Judge    *application.Judge
	Provider typesafe.Provider
	Model    string
	Key      string
	Notice   string
}

// JevJudge builds the Jev judge when settings enable it. getenv resolves the
// provider's key variable (OPENROUTER_API_KEY or TYPESAFE_API_KEY); the
// caller hands it the key it resolved for that variable, saved credentials
// included. The error is a settings combination the reader also refuses.
func JevJudge(settings *storage.JevSettings, getenv func(string) string) (Jev, error) {
	if !settings.Enabled() {
		return Jev{}, nil
	}
	policy, err := application.ParseJudgePolicy(settings.JudgePolicy)
	if err != nil {
		return Jev{}, err
	}
	if settings.V2Supersede && policy != application.JudgePolicyAXLRv2 {
		return Jev{}, errors.New("jev.v2_supersede needs jev.judge_policy axlr-v2")
	}
	provider, err := typesafe.LookupProvider(settings.Provider)
	if err != nil {
		return Jev{}, err
	}
	model := settings.Model
	if model == "" {
		model = provider.DefaultModel
	}
	key := strings.TrimSpace(getenv(provider.KeyVariable))
	jev := Jev{Provider: provider, Model: model, Key: key}
	client, err := typesafe.New(typesafe.Config{Provider: provider.Name, APIKey: key, Model: model, Timeout: time.Duration(settings.TimeoutMS) * time.Millisecond})
	if err != nil {
		jev.Notice = fmt.Sprintf("Jev is off: %v", err)
		if errors.Is(err, typesafe.ErrMissingKey) {
			jev.Notice += missingKeyHint(provider)
		}
		return jev, nil
	}
	decisions := application.JudgeDecisions{Policy: policy, Supersede: settings.V2Supersede, Model: model}
	// The guard stops asking once the provider refuses the key or the
	// credits (issue #298); under it each call that is made goes to the
	// session's receipt (issue #318).
	jev.Judge = &application.Judge{Port: &application.GuardedJudgement{Port: application.JournaledJudgement{Port: client}}, Tool: settings.Tool, FinalCheck: settings.FinalCheck, Threshold: settings.FinalThreshold, Decisions: decisions}
	return jev, nil
}

// missingKeyHint names the other route, which needs the other key.
func missingKeyHint(provider typesafe.Provider) string {
	if provider.Name == typesafe.ProviderOpenRouter {
		return ` (set it, or set jev.provider to "typesafe" to use TYPESAFE_API_KEY)`
	}
	return ` (set it, or set jev.provider to "openrouter" to use OPENROUTER_API_KEY)`
}

// SettleWith hands Jev to the settlement under the final check's policy:
// the port alone would leave the settlement asking the legacy questions.
func SettleWith(c *application.SessionCeremony, judge *application.Judge) {
	c.Judge, c.Decisions = judge.Port, judge.Decisions
}
