package contract

import (
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/domain"
)

// Issue #264: every execution file holds its fields spelled exactly as
// the contract's, at every level, each once. encoding/json took "Profile"
// for "profile" and kept the last of the two.
func TestExecutionFilesRefuseFieldsSpelledOtherwise(t *testing.T) {
	parsers := map[string]func([]byte) error{
		"policy":      func(raw []byte) error { _, err := ParseExecutionPolicy(raw); return err },
		"budget":      func(raw []byte) error { _, err := ParseExecutionBudget(raw); return err },
		"sandbox":     func(raw []byte) error { _, err := ParseExecutionSandbox(raw); return err },
		"routing":     func(raw []byte) error { _, err := ParseExecutionRouting(raw); return err },
		"skills":      func(raw []byte) error { _, err := ParseExecutionSkills(raw); return err },
		"correlation": func(raw []byte) error { _, err := ParseExecutionCorrelation(raw); return err },
	}
	for name, tc := range map[string]struct{ file, raw, field string }{
		"sandbox Profile after profile": {"sandbox", `{"profile":"process","egress":"none","Profile":"none","Egress":"full"}`, `"Profile"`},
		"sandbox container Image":       {"sandbox", `{"profile":"container","container":{"image":"a:1","Image":"b:2"}}`, `"container.Image"`},
		"policy Tools Deny":             {"policy", `{"level":"act-within-policy","tools":{"deny":[{"name":"local_read"}]},"Tools":{"Deny":[]}}`, `"Tools"`},
		"policy rule Name":              {"policy", `{"level":"observe","tools":{"deny":[{"name":"local_read","Name":"x"}]}}`, `"tools.deny[0].Name"`},
		"policy LEVEL":                  {"policy", `{"LEVEL":"observe","tools":{}}`, `"LEVEL"`},
		"policy wrapper Policy":         {"policy", `{"Policy":{"Level":"act-within-policy"}}`, `"Policy"`},
		"policy argument twice":         {"policy", `{"level":"observe","tools":{"deny":[{"name":"local_read","arguments":{"path":"docs/**","path":"x"}}]}}`, `given twice`},
		"policy level twice":            {"policy", `{"level":"observe","level":"act-within-policy","tools":{}}`, `given twice`},
		"routing Allow_Remote":          {"routing", `{"candidates":["local/m"],"objective":"cost","allow_remote_providers":false,"Allow_Remote_Providers":true}`, `"Allow_Remote_Providers"`},
		"correlation BOT_ID":            {"correlation", `{"correlation":{"bot_id":"a","BOT_ID":"b"}}`, `"BOT_ID"`},
		"budget wrapper Budget":         {"budget", `{"Budget":{"Usd":0.0}}`, `"Budget"`},
		"budget Seconds":                {"budget", `{"seconds":60,"Seconds":1}`, `"Seconds"`},
		"skills pin Name":               {"skills", `[{"name":"a","version":"1.0.0","Name":"b"}]`, `"[0].Name"`},
	} {
		t.Run(name, func(t *testing.T) {
			err := parsers[tc.file]([]byte(tc.raw))
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("err %v, want one naming %s", err, tc.field)
			}
		})
	}
	// A null file, or a null object in the wrapper, is no budget: a
	// program that meant limits and wrote null ran unbounded.
	for name, raw := range map[string]string{"null": `null`, "wrapped null": `{"budget":null}`, "number": `1`} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseExecutionBudget([]byte(raw)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	for _, file := range []string{"policy", "sandbox", "routing", "correlation"} {
		if err := parsers[file]([]byte(`{"` + file + `":null}`)); err == nil {
			t.Fatalf("%s: a null object accepted", file)
		}
	}
	if err := parsers["skills"]([]byte(`{"skills":null}`)); err == nil {
		t.Fatal("skills: null accepted")
	}
}

// The contract's own spellings still parse, wrapped or bare.
func TestExecutionFilesTakeTheContractsSpelling(t *testing.T) {
	sandbox, err := ParseExecutionSandbox([]byte(`{"sandbox":{"profile":"process","egress":"none"}}`))
	if err != nil || sandbox.Profile != domain.SandboxProfileProcess {
		t.Fatalf("%+v %v", sandbox, err)
	}
	routing, err := ParseExecutionRouting([]byte(`{"candidates":["local/m"],"objective":"cost","allow_remote_providers":false}`))
	if err != nil || routing.AllowsRemote() {
		t.Fatalf("%+v %v", routing, err)
	}
	budget, err := ParseExecutionBudget([]byte(`{"budget":{"seconds":60,"usd":0.5}}`))
	if err != nil || budget.Seconds() != 60 {
		t.Fatalf("%+v %v", budget, err)
	}
	correlation, err := ParseExecutionCorrelation([]byte(`{"bot_id":"a","task_id":"t"}`))
	if err != nil || correlation.BotID != "a" {
		t.Fatalf("%+v %v", correlation, err)
	}
	if _, err := ParseExecutionSkills([]byte(`{"skills":[{"name":"ab","version":"1.0.0","catalog":"c"}]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseExecutionPolicy([]byte(`{"policy":{"level":"observe","tools":{"allow":[{"name":"local_read","arguments":{"path":"docs/**","Path":"x"}}]}}}`)); err != nil {
		t.Fatalf("an argument's name is the tool's own, any case: %v", err)
	}
}

// A body nested past maxExactDepth is refused before it is walked, closed
// or not.
func TestExactFieldsBoundsTheNesting(t *testing.T) {
	var target struct {
		X any `json:"x"`
	}
	for _, depth := range []int{maxExactDepth + 1, 1 << 20} {
		raw := `{"x":` + strings.Repeat("[", depth) + strings.Repeat("]", depth) + `}`
		if err := ExactFields([]byte(raw), &target); err == nil || !strings.Contains(err.Error(), "too deep") {
			t.Fatalf("depth %d: %v", depth, err)
		}
	}
	raw := `{"x":` + strings.Repeat("[", 100) + strings.Repeat("]", 100) + `}`
	if err := ExactFields([]byte(raw), &target); err != nil {
		t.Fatal(err)
	}
}
