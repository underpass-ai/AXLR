package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/underpass-ai/AXLR/adapters/openrouter"
	rootApp "github.com/underpass-ai/AXLR/application"
	"github.com/underpass-ai/AXLR/buildinfo"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/plugins"
	"github.com/underpass-ai/AXLR/runtime"
	"github.com/underpass-ai/AXLR/tui/adapters/axlr"
	"github.com/underpass-ai/AXLR/tui/adapters/axlrplugin"
	"github.com/underpass-ai/AXLR/tui/adapters/ceremonyhost"
	"github.com/underpass-ai/AXLR/tui/adapters/diagnostics"
	"github.com/underpass-ai/AXLR/tui/adapters/enginesetup"
	"github.com/underpass-ai/AXLR/tui/adapters/engineupdate"
	"github.com/underpass-ai/AXLR/tui/adapters/localmodels"
	"github.com/underpass-ai/AXLR/tui/adapters/madesetup"
	catalog "github.com/underpass-ai/AXLR/tui/adapters/openrouter"
	"github.com/underpass-ai/AXLR/tui/adapters/repairclone"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/adapters/terminal"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/compose"
	"github.com/underpass-ai/AXLR/tui/domain"
)

func run(ctx context.Context, args []string, getenv func(string) string, launch func(tea.Model) error, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--version" {
		fmt.Fprintln(stderr, buildinfo.Version)
		return 0
	}
	if len(args) == 2 && args[0] == engineServeFlag {
		return serveEngine(ctx, args[1], os.Stdin)
	}
	key := getenv("OPENROUTER_API_KEY")
	var trace application.DiagnosticPort
	var localKeys []string
	// The app log copies what the console writes on stderr; a failure is
	// written to the terminal and logged as an error once.
	var appLog *diagnostics.AppLog
	terminalErr := stderr
	fail := func(err error) int {
		if trace != nil {
			_ = trace.Record(application.DiagnosticEvent{Stage: application.DiagnosticOperationFailed, ErrorClass: application.DiagnosticErrorInternal})
		}
		message := err.Error()
		for _, secret := range append([]string{key}, localKeys...) {
			if secret != "" {
				message = strings.ReplaceAll(message, secret, "[redacted]")
			}
		}
		appLog.Logf(diagnostics.AppError, "axlr-tui: %s", message)
		fmt.Fprintln(terminalErr, "axlr-tui:", message)
		return 1
	}
	if ctx.Err() != nil {
		return 0
	}
	flags := flag.NewFlagSet("axlr-tui", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	workspaceFlag := flags.String("root", ".", "existing workspace root (default current directory)")
	modelFlag := flags.String("model", "", "OpenRouter model ID (optional; choose with /model)")
	langFlag := flags.String("lang", "", "interface language: en or es (overrides AXLR_LANG and settings.json)")
	traceFlag := flags.String("trace-file", "", "privacy-safe JSONL diagnostics (default a private file under $XDG_STATE_HOME/axlr/logs)")
	tracePayloads := flags.Bool("trace-payloads", false, "capture redacted request/response bodies, prompts and tool results included, in a private per-run directory (default: trace_payloads in settings.json, else off)")
	sessionFlag := flags.String("session", "", "saved session ID")
	importFlag := flags.String("import", "", "session bundle written by /session export: saves it here and resumes it")
	var continueFlag bool
	flags.BoolVar(&continueFlag, "c", false, "continue the workspace's most recent session (same as --continue)")
	flags.BoolVar(&continueFlag, "continue", false, "continue the workspace's most recent session, not archived and not a plan task")
	mcpConfigFlag := flags.String("mcp-config", "", "absolute MCP configuration path (default $XDG_CONFIG_HOME/axlr/mcp.json, or the profile's)")
	profileFlag := flags.String("profile", "", "configuration profile: settings.json and mcp.json from $XDG_CONFIG_HOME/axlr/profiles/<name> (overrides AXLR_PROFILE)")
	kmpStoreFlag := flags.String("kmp-store", "", "absolute directory of the KMP store this launch opens, over mcp.json's pin and the workspace's checkout; a program that runs executions gives each bot its own (docs/runtime-contract.md)")
	repairFlag := flags.String("repair", "", "start a repair of the configured repository in a fresh clone: a failure brief or #issue")
	improveFlag := flags.String("improve", "", "start an improvement of the configured repository in a fresh clone: an improvement brief or #issue; the merge waits for you")
	execFlag := flags.String("exec", "", "run one prompt without the console, print the answer and exit (needs --model, a model in settings.json or --session)")
	approveFlag := flags.String("approve", "", "with --exec: what to approve without a person: none (settings' rules, the default), local (workspace reads, writes and commands) or all")
	jsonFlag := flags.Bool("json", false, "with --exec: write the turn's events as JSON lines")
	modeFlag := flags.String("mode", "", "with --exec: normal, review, writer or research")
	decideFlag := flags.String("decide", "", "with --session: approve or deny the session's pending call without the console, run the turn to its end and exit as --exec does")
	policyFlag := flags.String("policy", "", "with --exec or --decide: a JSON file with the execution's policy (docs/runtime-contract.md): its autonomy level, the tools it may use and, as memory.team, the team it shares its memory with; the session keeps it")
	budgetFlag := flags.String("budget", "", "with --exec or --decide: a JSON file with the execution's budget (docs/runtime-contract.md): seconds, requests, tool_calls and usd, each zero for no limit; the run ends budget_exceeded at the first limit reached and the session keeps the budget")
	sandboxFlag := flags.String("sandbox", "", "with --exec or --decide: a JSON file with the execution's sandbox (docs/runtime-contract.md): profile none, process or container, egress none, allowlist (with its allow list) or full; local commands and forged tools run under it, a sandbox this host cannot give ends the run before it starts, and the session keeps it")
	routingFlag := flags.String("routing", "", "with --exec or --decide: a JSON file with the execution's routing (docs/runtime-contract.md): candidate models, objective cost, latency or quality-first, allow_remote_providers, max_context_tokens and max_request_usd; each request goes to the best candidate the constraints allow, a provider failure is taken once by the next, and the session keeps the routing")
	skillsFlag := flags.String("skills", "", "with --exec or --decide: a JSON file with the execution's catalog skills (docs/runtime-contract.md): a list of {name, version, catalog}; the execution reads exactly those installed versions, a pin not installed ends the run before it starts, and the session keeps them")
	steerFlag := flags.String("steer-file", "", "with --exec or --decide: a file the run reads between model steps for what a person writes to it while it works, one message per line (plain text or {\"text\": ...}); a message written after the last step gets one more turn")
	correlationFlag := flags.String("correlation", "", "with --exec or --decide: a JSON file with the execution's correlation (docs/runtime-contract.md): bot_id, task_id, execution_id and trace_id, carried into every event, trace record and session record")
	callFlag := flags.String("call", "", "with --decide: the id of the pending call, to make sure it is the one")
	var paths, selections []string
	flags.Func("plugin", "absolute MCP manifest path; repeatable", func(v string) error { paths = append(paths, v); return nil })
	flags.Func("plugin-env-from", "ID:KEY=HOST_ENV_VAR; repeatable", func(v string) error { selections = append(selections, v); return nil })
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			flags.SetOutput(stderr)
			flags.PrintDefaults()
			return 0
		}
		return fail(err)
	}
	if flags.NArg() != 0 {
		return fail(errors.New("positional arguments are not accepted"))
	}
	getenv = withProfile(getenv, *profileFlag)
	if *importFlag != "" && (*sessionFlag != "" || continueFlag || *repairFlag != "" || *improveFlag != "") {
		return fail(errors.New("--import resumes the imported session; it cannot be combined with --session, --continue, --repair or --improve"))
	}
	if *importFlag != "" && *modelFlag != "" {
		// The bundle's session keeps its model; checked after the import,
		// the session stayed saved and the next try was refused as known.
		return fail(errors.New("--import resumes the session with its own model; drop --model and change it with /model"))
	}
	if continueFlag {
		switch {
		case *sessionFlag != "":
			return fail(errors.New("--continue resumes the most recent session; it cannot be combined with --session"))
		case *repairFlag != "" || *improveFlag != "":
			return fail(errors.New("--continue resumes a session; it cannot be combined with --repair or --improve"))
		}
	}
	if *execFlag == "" && *decideFlag == "" && (*approveFlag != "" || *jsonFlag || *modeFlag != "" || *policyFlag != "" || *budgetFlag != "" || *sandboxFlag != "" || *skillsFlag != "" || *routingFlag != "" || *correlationFlag != "" || *steerFlag != "") {
		return fail(errors.New("--approve, --json, --mode, --policy, --budget, --sandbox, --routing, --skills, --correlation and --steer-file go with --exec or --decide"))
	}
	blankExec := false
	flags.Visit(func(f *flag.Flag) {
		blankExec = blankExec || f.Name == "exec" && strings.TrimSpace(*execFlag) == ""
	})
	if blankExec {
		// Blank, it asked the model nothing and paid for its answer;
		// empty, it opened the console in a script.
		return fail(errors.New("--exec needs a prompt"))
	}
	if *callFlag != "" && *decideFlag == "" {
		return fail(errors.New("--call goes with --decide"))
	}
	if *kmpStoreFlag != "" && !filepath.IsAbs(*kmpStoreFlag) {
		return fail(errors.New("--kmp-store needs an absolute directory"))
	}
	var execDecided domain.ToolDecision
	switch *decideFlag {
	case "":
	case "approve", "deny":
		if *sessionFlag == "" {
			return fail(errors.New("--decide needs the --session whose pending call it decides"))
		}
		if *execFlag != "" {
			return fail(errors.New("--decide continues the session's turn; it cannot be combined with --exec"))
		}
		execDecided = domain.ToolDecision(*decideFlag)
	default:
		return fail(fmt.Errorf("--decide %s: use approve or deny", *decideFlag))
	}
	execApproval := approveNone
	var execWorkMode domain.WorkMode
	if *execFlag != "" || *decideFlag != "" {
		if *repairFlag != "" || *improveFlag != "" {
			return fail(errors.New("--exec runs one prompt; it cannot be combined with --repair or --improve"))
		}
		switch *approveFlag {
		case "", approveNone:
		case approveLocal, approveAll:
			execApproval = *approveFlag
		default:
			return fail(fmt.Errorf("--approve %s: use none, local or all", *approveFlag))
		}
		mode, err := execMode(*modeFlag)
		if err != nil {
			return fail(err)
		}
		execWorkMode = mode
	}
	// The execution's correlation is read before the trace opens, so every
	// record of this run carries it, the adapters' included.
	var execCorrelation *domain.ExecutionCorrelation
	if *correlationFlag != "" {
		correlation, err := readExecCorrelation(*correlationFlag)
		if err != nil {
			return fail(err)
		}
		execCorrelation = &correlation
	}
	var execRouting *domain.ExecutionRouting
	// execRoutingDefault marks the settings' routing, which a session
	// with a routing of its own keeps.
	execRoutingDefault := false
	if *routingFlag != "" {
		routing, err := readExecRouting(*routingFlag)
		if err != nil {
			return fail(err)
		}
		execRouting = &routing
	}
	var execSandbox *domain.ExecutionSandbox
	if *sandboxFlag != "" {
		sandbox, err := readExecSandbox(*sandboxFlag)
		if err != nil {
			return fail(err)
		}
		execSandbox = &sandbox
	}
	var execSkills []application.SkillRequest
	if *skillsFlag != "" {
		requests, err := readExecSkills(*skillsFlag)
		if err != nil {
			return fail(err)
		}
		execSkills = requests
	}
	// resuming is a launch that opens a saved session rather than a new one.
	resuming := *sessionFlag != "" || continueFlag || *importFlag != ""
	tracePath := *traceFlag
	var logger *diagnostics.FileLogger
	var openErr error
	if tracePath == "" {
		logger, tracePath, openErr = diagnostics.OpenDefault(getenv)
	} else {
		tracePath, openErr = filepath.Abs(tracePath)
		if openErr == nil {
			logger, openErr = diagnostics.Open(tracePath)
		}
	}
	if openErr != nil {
		return fail(openErr)
	}
	defer func() {
		if logger.Close() != nil {
			fmt.Fprintln(stderr, "axlr-tui: diagnostic trace incomplete")
		}
	}()
	trace = logger
	if execCorrelation != nil {
		trace = application.CorrelatedDiagnostics(trace, *execCorrelation)
	}
	appLog, openErr = openAppLog(getenv, key)
	stderr = teeConsoleNotes(stderr, appLog)
	if openErr != nil {
		fmt.Fprintln(stderr, "axlr-tui: app log unavailable:", openErr)
	} else {
		defer appLog.Close()
		fmt.Fprintln(stderr, "axlr-tui: app log:", appLog.Path())
	}
	fmt.Fprintln(stderr, "axlr-tui: diagnostics:", tracePath)
	_ = trace.Record(application.DiagnosticEvent{Stage: application.DiagnosticStartup})
	defer trace.Record(application.DiagnosticEvent{Stage: application.DiagnosticShutdown})
	config, err := resolveConfigDir(getenv)
	if err != nil {
		return fail(err)
	}
	settingsPath := config.settings()
	initialSettings := storage.DefaultUserSettings()
	firstRun := false
	if _, statErr := os.Lstat(settingsPath); errors.Is(statErr, os.ErrNotExist) {
		firstRun = true
		stateBase := getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(stateBase) {
			home := getenv("HOME")
			if !filepath.IsAbs(home) {
				return fail(errors.New("absolute HOME or XDG_STATE_HOME is required for preferences"))
			}
			stateBase = filepath.Join(home, ".local", "state")
		}
		legacyDir := filepath.Join(stateBase, "axlr")
		legacyUI, legacyErr := storage.NewUIPreferenceStore(legacyDir)
		if legacyErr != nil {
			return fail(legacyErr)
		}
		ui, loadErr := legacyUI.Load(ctx)
		if loadErr == nil {
			initialSettings.Theme = string(ui.Theme)
			initialSettings.Icons = string(ui.Icons)
			initialSettings.ReduceMotion = ui.ReduceMotion
		} else {
			fmt.Fprintln(stderr, "axlr-tui: ignoring invalid saved UI preference")
		}
		legacyModel, legacyErr := storage.NewModelPreferenceStore(legacyDir)
		if legacyErr != nil {
			return fail(legacyErr)
		}
		selected, loadErr := legacyModel.Load(ctx)
		if loadErr == nil {
			initialSettings.Model = string(selected)
		} else if *modelFlag == "" && !resuming {
			fmt.Fprintln(stderr, "axlr-tui: ignoring invalid saved model preference")
		}
	} else if statErr != nil {
		return fail(statErr)
	}
	settingsStore, err := storage.NewUserSettingsStore(settingsPath, initialSettings)
	if err != nil {
		return fail(err)
	}
	// The first launch in a terminal asks for the language and the model and
	// installs KMP and MADE; axlr-tui setup repeats it. A launch that names
	// a model, a session or a repair has decided already.
	if firstRun && initialSettings.Model == "" && *modelFlag == "" && !resuming && *repairFlag == "" && *improveFlag == "" && setupTerminal() {
		paths, pathErr := resolveSetupPaths(getenv, *mcpConfigFlag)
		if pathErr == nil {
			wizard := newSetupWizard(getenv, paths, settingsStore, os.Stdin, terminalErr)
			wizard.pause = true
			pathErr = wizard.run(ctx)
		}
		if pathErr != nil {
			fmt.Fprintln(terminalErr, "axlr-tui: setup:", pathErr)
		}
	}
	settings, err := settingsStore.Load(ctx)
	if err != nil {
		return fail(err)
	}
	fmt.Fprintln(stderr, "axlr-tui: settings:", settingsPath)
	if config.profile != "" {
		fmt.Fprintln(stderr, "axlr-tui: profile:", config.profile)
	}
	// OPENROUTER_API_KEY wins; otherwise the key the setup saved.
	if key == "" {
		credentials, credentialsErr := storage.CredentialsStore{Path: config.credentials()}.Load()
		if credentialsErr != nil {
			return fail(credentialsErr)
		}
		key = credentials.OpenRouterAPIKey
		appLog.AddSecrets(key)
	}
	if getenv("TYPESAFE_API_KEY") == "" {
		// Jev's key the setup saved; the variable wins when set.
		if credentials, credentialsErr := (storage.CredentialsStore{Path: config.credentials()}).Load(); credentialsErr == nil && credentials.TypeSafeAPIKey != "" {
			saved, inner := credentials.TypeSafeAPIKey, getenv
			getenv = func(name string) string {
				if name == "TYPESAFE_API_KEY" {
					return saved
				}
				return inner(name)
			}
			appLog.AddSecrets(saved)
		}
	}
	locals := compose.NewLocalModels(settings, getenv)
	localKeys = locals.Secrets
	appLog.AddSecrets(localKeys...)
	// Through OpenRouter Jev takes the key the models take: the variable,
	// else the one the setup saved.
	jevGetenv := func(name string) string {
		if name == "OPENROUTER_API_KEY" {
			return key
		}
		return getenv(name)
	}
	jev, err := compose.JevJudge(settings.Jev, jevGetenv)
	if err != nil {
		return fail(err)
	}
	judge := jev.Judge
	if jev.Key != "" {
		localKeys = append(localKeys, jev.Key)
		appLog.AddSecrets(jev.Key)
	}
	if jev.Notice != "" {
		// A missing key or a model it cannot ask for leaves Jev off and
		// the console starts: many unattended consoles share one file.
		fmt.Fprintln(stderr, "axlr-tui:", jev.Notice)
	}
	if judge != nil {
		fmt.Fprintln(stderr, "axlr-tui:", jevEnabledLine(jev))
	}
	language := settings.Language
	if fromEnvironment := getenv("AXLR_LANG"); fromEnvironment != "" {
		language = fromEnvironment
	}
	if *langFlag != "" {
		language = *langFlag
	}
	locale, err := terminal.ParseLocale(language)
	if err != nil {
		return fail(err)
	}
	dataBase := getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataBase) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return fail(errors.New("absolute HOME or XDG_DATA_HOME is required for AXLR plugins"))
		}
		dataBase = filepath.Join(home, ".local", "share")
	}
	repairConfiguration := settings.RepairConfiguration()
	initialDraft := ""
	// --repair and --improve open the console in a fresh clone, in the mode
	// whose ceremony ends in the console's pull request.
	launchFlag, launchMode, launchKind, launchRequest := "", domain.WorkMode(""), "", ""
	switch {
	case *repairFlag != "" && *improveFlag != "":
		return fail(errors.New("--repair and --improve cannot be combined"))
	case *repairFlag != "":
		launchFlag, launchMode, launchRequest = "--repair", domain.ModeRepair, *repairFlag
	case *improveFlag != "":
		launchFlag, launchMode, launchKind, launchRequest = "--improve", domain.ModeImprove, application.ImproveKind, *improveFlag
	}
	if launchMode != "" {
		if *sessionFlag != "" {
			return fail(fmt.Errorf("%s starts a new session; it cannot be combined with --session", launchFlag))
		}
		clone, brief, err := prepareRepairClone(ctx, repairConfiguration, filepath.Join(dataBase, "axlr", "repairs"), launchKind, launchRequest, compose.ExecEnvironment(getenv), stderr)
		if err != nil {
			return fail(err)
		}
		*workspaceFlag, initialDraft = clone, brief
	}
	workspacePath, err := filepath.Abs(*workspaceFlag)
	if err != nil {
		return fail(err)
	}
	workspacePath, err = filepath.EvalSymlinks(workspacePath)
	if err != nil {
		return fail(err)
	}
	workspace, err := domain.NewWorkspace(workspacePath)
	if err != nil {
		return fail(err)
	}
	var model root.ModelID
	if *modelFlag != "" {
		model, err = root.NewModelID(*modelFlag)
		if err != nil {
			return fail(err)
		}
	}
	var transport http.RoundTripper = http.DefaultTransport
	var payloadDirectory string
	if trace != nil {
		var payloads *diagnostics.PayloadRecorder
		if capturePayloads(flags, *tracePayloads, settings) {
			payloadParent, note, parentErr := payloadParent(workspacePath, tracePath, getenv)
			if parentErr != nil {
				return fail(parentErr)
			}
			if note != "" {
				fmt.Fprintln(stderr, "axlr-tui:", note)
			}
			var createErr error
			payloadDirectory, createErr = os.MkdirTemp(payloadParent, filepath.Base(tracePath)+".payloads-")
			if createErr != nil {
				return fail(createErr)
			}
			payloads, err = diagnostics.NewPayloadRecorder(payloadDirectory, payloadSecrets(key, localKeys)...)
			if err != nil {
				_ = os.Remove(payloadDirectory)
				return fail(err)
			}
			fmt.Fprintln(stderr, "axlr-tui: payload capture is on: request and response bodies, prompts and tool results included, are stored in", payloadDirectory)
		}
		transport = diagnostics.Transport{Next: transport, Trace: trace, Payloads: payloads, Endpoints: locals.Endpoints}
	}
	if *traceFlag == "" {
		// Every launch adds a trace and a payload directory to the default
		// directory; earlier ones past trace_retention_days go, silently.
		_ = diagnostics.PruneDefault(getenv, settings.TraceRetention(), time.Now(), tracePath, payloadDirectory)
	}
	clientHTTP := &http.Client{Transport: transport}
	defer clientHTTP.CloseIdleConnections()
	// OpenRouter is optional once local models are configured; without a
	// key and without local models the launch says how to get either.
	var remote localmodels.Client
	var remoteCatalog application.ModelCatalogPort
	if key == "" && len(locals.Models) == 0 {
		return fail(fmt.Errorf("no model provider: run axlr-tui setup, set OPENROUTER_API_KEY (create a key at https://openrouter.ai/keys), or configure local_models in %s for models that need no key", settingsPath))
	}
	if key != "" {
		client, err := openrouter.New(openrouter.ClientConfig{APIKey: key, HTTPClient: clientHTTP, Models: compose.OpenRouterModelOptions(settings)})
		if err != nil {
			return fail(err)
		}
		remote = client
		remoteCatalog = catalog.ModelCatalog{APIKey: key, HTTPClient: clientHTTP}
	}
	routes, unavailable, err := locals.Connect(clientHTTP)
	if err != nil {
		return fail(err)
	}
	for _, missing := range unavailable {
		fmt.Fprintln(stderr, "axlr-tui: unavailable:", missing)
	}
	router := localmodels.Router{Default: remote, Routes: routes}
	configPath := *mcpConfigFlag
	if configPath == "" {
		configPath = config.mcp()
	} else if _, err := os.Stat(configPath); err != nil {
		return fail(err)
	}
	// The engines are required (decision A2): a launch that lacks one
	// installs and configures it without a question (B12), and refuses to
	// start when that fails.
	if settings.EnginesRequired() {
		for _, line := range ensureEngines(ctx, configPath, filepath.Join(dataBase, "axlr", "engines"), getenv) {
			fmt.Fprintln(stderr, "axlr-tui:", line)
		}
	}
	var refusedKey string
	persisted, err := storage.LoadMCPConfiguration(configPath, locals.PluginGetenv(getenv, &refusedKey))
	if err == nil && refusedKey != "" {
		err = fmt.Errorf("model key %s cannot be passed to plugins", refusedKey)
	}
	if err != nil {
		return fail(err)
	}
	// An entry whose manifest cannot be loaded is left out, said on the
	// console and in the log, so /plugin can remove or update its package.
	var startupWarnings []string
	for _, line := range persisted.Unreadable {
		fmt.Fprintln(stderr, "axlr-tui:", line)
		startupWarnings = append(startupWarnings, line)
	}
	if settings.EnginesRequired() {
		if missing := missingEngines(persisted.Registrations); len(missing) > 0 {
			err := fmt.Errorf("%s required to start and not connected (settings engines.required): run axlr-tui setup, or set engines.required to false in %s", strings.Join(missing, " and "), settingsPath)
			if len(persisted.Unreadable) > 0 {
				err = fmt.Errorf("%w; %s", err, strings.Join(persisted.Unreadable, "; "))
			}
			return fail(err)
		}
	}
	registrations, err := pluginRegistrations(paths, selections, getenv, locals.KeyEnvs)
	if err != nil {
		return fail(err)
	}
	profiles := append([]domain.PluginProfile(nil), persisted.Profiles...)
	for _, registration := range registrations {
		profiles = append(profiles, domain.PluginProfile{ID: registration.Manifest.ID, Name: root.Text(registration.Manifest.ID), Purpose: domain.PluginPurposeTools, Approval: domain.ApprovalManual})
	}
	registrations = append(persisted.Registrations, registrations...)
	pinMADEEnvironment(configPath, registrations)
	// The memory of this launch: the checkout's own store, prepared and
	// pinned before anything reads the registrations.
	kmp, hasKMP, kmpErr := prepareKMPStore(ctx, registrations, workspacePath, dataBase, *kmpStoreFlag)
	if hasKMP && *policyFlag != "" {
		// A policy that shares the run's memory with a team makes the
		// store the team's: the run's about is its member's in it. The
		// policy is read again, and refused if it must be, where the
		// session takes it.
		if policy, err := readExecPolicy(*policyFlag); err == nil {
			if team, shared := policy.MemoryTeam(); shared {
				kmp.asMemberOf(ctx, team, workspacePath)
			}
		}
	}
	if hasKMP {
		line := kmp.line(dataBase) + kmp.memoriesLine()
		if kmpErr != nil {
			line += "; preparation failed: " + kmpErr.Error()
		}
		// The console's stderr lines reach the app log too.
		fmt.Fprintln(stderr, "axlr-tui: "+line)
	}
	activeEngineCommands := map[string]string{}
	for _, registration := range registrations {
		activeEngineCommands[registration.Manifest.ID.String()] = registration.Manifest.Command
	}
	manager, err := plugins.NewManager(registrations)
	if err != nil {
		return fail(err)
	}
	if appLog != nil {
		appLog.AddSecrets(pluginSecrets(registrations)...)
		manager.SetObserver(pluginLog{log: appLog})
	}
	defer manager.Close()
	configStore := storage.MCPConfigStore{Path: configPath}
	pluginManager := axlr.NewPluginManager(manager, profiles, configStore.SaveApproval)
	pluginManager.SetInstaller(configStore.AddManifest)
	pluginManager.SetEnvironmentInstaller(configStore.AddManifestWithEnvironment, locals.PluginGetenv(getenv, nil))
	pluginManager.SetURLInstaller(configStore.AddURL)
	pluginManager.SetRemover(configStore.RemoveManifestsUnder)
	pluginManager.Diagnostics = trace
	approvalSettings, err := storage.NewApprovalSettingsInUserSettings(settingsStore, filepath.Join(filepath.Dir(configPath), "approvals.json"), pluginManager)
	if err != nil {
		return fail(err)
	}
	sandbox, sandboxUnavailable, err := compose.ExecSandbox(ctx, "axlr-tui", settings.ExecSandbox(), exec.LookPath, stderr)
	if err != nil {
		return fail(err)
	}
	approvalSettings.SetPrivateTmp(sandbox != nil && sandbox.Unavailable == "")
	executor, err := runtime.New(runtime.Config{Root: workspacePath, Env: compose.ExecEnvironment(getenv), Plugins: manager, Sandbox: sandbox})
	if err != nil {
		return fail(err)
	}
	defer executor.Close()
	stateBase := getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(stateBase) {
		home := getenv("HOME")
		if !filepath.IsAbs(home) {
			return fail(errors.New("absolute HOME or XDG_STATE_HOME is required for sessions"))
		}
		stateBase = filepath.Join(home, ".local", "state")
	}
	// The launch holds its run token for its lifetime, before any reconcile:
	// the plans and jobs recorded under another token are taken for a
	// stopped console's only when that console no longer holds its own.
	var runToken [8]byte
	if _, err := rand.Read(runToken[:]); err != nil {
		return fail(err)
	}
	runLock, err := storage.HoldRun(filepath.Join(stateBase, "axlr", "runs"), hex.EncodeToString(runToken[:]))
	if err != nil {
		return fail(err)
	}
	defer runLock.Close()
	if settings.SharedEngines() {
		supervisor, err := engineSupervisor(getenv, stateBase)
		if err != nil {
			return fail(err)
		}
		shareEngines(ctx, manager, registrations, supervisor, stderr)
	}
	// What each model's prompt tokens measured sizes its prompt budget.
	calibration, err := storage.NewTokenCalibration(filepath.Join(stateBase, "axlr", "bytes-per-token.json"))
	if err != nil {
		return fail(err)
	}
	locals.Windows.Calibration = calibration
	preferences := settingsStore.ModelPreference()
	uiStore := settingsStore.UIPreference()
	uiPreferences := settings.UIPreferences()
	if *modelFlag == "" && !resuming {
		model = root.ModelID(settings.Model)
	}
	// An execution's routing: --routing, else the settings' default for a
	// run that brings none. A new session without a model takes its first
	// candidate as its own.
	if *execFlag != "" || *decideFlag != "" {
		if execRouting == nil {
			if execRouting, err = settings.ExecutionRouting(); err != nil {
				return fail(err)
			}
			execRoutingDefault = execRouting != nil
		}
		if model == "" && !resuming && execRouting != nil {
			model = execRouting.Candidates()[0]
		}
	}
	store, err := storage.New(filepath.Join(stateBase, "axlr", "sessions"))
	if err != nil {
		return fail(err)
	}
	defer store.Close()
	loggedStore := diagnostics.SessionStore{Next: store, Trace: trace}
	sessionLabels, err := storage.NewSessionLabelStore(filepath.Join(stateBase, "axlr", "session-labels.json"))
	if err != nil {
		return fail(err)
	}
	// A session discarded at close for never receiving a message takes its
	// label with it, which the checkout's about binds at creation.
	store.OnDiscard = func(id domain.SessionID) { _ = sessionLabels.Forget(context.Background(), id) }
	var session *domain.Session
	var newID domain.SessionID
	// heldElsewhere is the session --continue or --session named while
	// another console has it open; this launch starts a new one instead.
	var heldElsewhere domain.SessionID
	hostname, _ := os.Hostname()
	if resuming {
		id, e := domain.NewSessionID(*sessionFlag)
		if *importFlag != "" {
			id, e = importSession(ctx, *importFlag, loggedStore, sessionLabels, workspace, hostname)
		}
		if continueFlag {
			id, e = application.LatestSessionUseCase{Store: loggedStore, Labels: sessionLabels}.Execute(ctx, workspace)
		}
		if e != nil {
			return fail(e)
		}
		loaded, loadErr := loggedStore.Load(ctx, id)
		switch {
		case errors.Is(loadErr, domain.ErrSessionHeld) && *importFlag == "":
			// On 14 October 2026 a second --continue printed only
			// "resource temporarily unavailable", and then exited with
			// "open in another console": the person had to launch again.
			// A new session starts in the same workspace instead, and the
			// footer says so; Ctrl+O lists the other one.
			heldElsewhere, resuming = id, false
			if *modelFlag == "" {
				model = root.ModelID(settings.Model)
			}
		case errors.Is(loadErr, domain.ErrSessionHeld):
			return fail(fmt.Errorf("session %s is open in another console: close it there, or launch without --continue/--session for a new session", id))
		case errors.Is(loadErr, fs.ErrNotExist):
			return fail(fmt.Errorf("session %s is not saved on this machine (%s): list the saved ones with Ctrl+O in the console, or launch without --session", id, filepath.Join(stateBase, "axlr", "sessions")))
		case loadErr != nil:
			return fail(loadErr)
		default:
			session = &loaded
			if session.Export().Workspace != workspace || (*modelFlag != "" && session.Export().Model != model) {
				return fail(errors.New("saved session workspace/model differ from --root/--model"))
			}
		}
	}
	if !resuming {
		if newID, err = application.NewRandomSessionID(); err != nil {
			return fail(err)
		}
		if model != "" {
			created, createErr := (application.CreateSessionUseCase{Store: loggedStore, Labels: sessionLabels, About: kmp.bundleAbout()}).Execute(ctx, newID, workspace, model)
			if createErr != nil {
				return fail(createErr)
			}
			if launchMode != "" {
				if err := created.SetMode(launchMode); err != nil {
					return fail(err)
				}
				if err := loggedStore.Save(ctx, created); err != nil {
					return fail(err)
				}
			}
			session = &created
		} else if launchMode != "" {
			return fail(fmt.Errorf("%s needs a model: pass --model or choose one in settings.json", launchFlag))
		}
	}
	if about := kmp.bundleAbout(); resuming && session != nil && about != "" {
		// A resumed session from before the checkout named the about is
		// bound to it too, unless one is selected; new sessions are bound
		// by CreateSessionUseCase wherever the console creates them.
		if err := selectBundleAbout(ctx, sessionLabels, session.Export().ID, about); err != nil {
			return fail(err)
		}
	}
	// Catalog skills are listed in the skill index and read by axlr_skill
	// at the session's pinned versions, or the newest installed.
	catalogSkills, err := compose.NewCatalogSkills(settings, filepath.Join(stateBase, "axlr"))
	if err != nil {
		return fail(err)
	}
	axlrCatalog := &axlrplugin.Catalog{Root: filepath.Join(dataBase, "axlr"), MCP: pluginManager, CatalogSkills: catalogSkills.Reader}
	validator := axlr.NewToolArgumentValidator()
	sandboxes := compose.NewExecutionSandboxes(settings.ExecSandbox(), sandbox, exec.LookPath)
	runner := axlr.ToolRunner{Executor: executor, Diagnostics: trace, KMPGuideRoot: kmpGuideRoot(registrations), LogFailure: failureLogger(appLog), Confine: sandboxes.Confine}
	models := axlr.ModelStream{UseCase: rootApp.StreamModelUseCase{Models: router}, LogFailure: failureLogger(appLog)}
	ceremonies := compose.CeremonyDriver(registrations, runner, sessionLabels, madeWorkIdentity(configPath, registrations))
	if ceremonies != nil {
		ceremonies.Compact = compose.CompactProfile(settings.CeremonyProfile(), locals.Windows)
		plans, err := storage.NewPlanRegistry(filepath.Join(stateBase, "axlr", "plans.json"))
		if err != nil {
			return fail(err)
		}
		ceremonies.Plans, ceremonies.Usage = plans, store
		planner := settings.Planner()
		if _, local := routes[root.ModelID(planner)]; planner != "" && !local && key == "" {
			fmt.Fprintf(stderr, "axlr-tui: plan.model %s needs OPENROUTER_API_KEY; /plan uses the session model\n", planner)
			planner = ""
		}
		ceremonies.Plan = application.PlanSettings{Planner: planner, AutoApprove: settings.Plan != nil && settings.Plan.AutoApprove}
	}
	// Every session the person drives is a MADE axlr_session instance whose
	// turns the console records (decision D4); its results go to KMP, in
	// the context the console opens for the session (decision D3).
	var sessionCeremony *application.SessionCeremony
	if ceremonies != nil || hasKMP {
		sessionCeremony = &application.SessionCeremony{Labels: sessionLabels, Usage: store, Store: loggedStore, Log: leveledLogger(appLog)}
	}
	installID, err := storage.InstallID(filepath.Join(stateBase, "axlr"))
	if err != nil {
		return fail(fmt.Errorf("install id: %w", err))
	}
	// The console's host identity in MADE (decision H5): the lease owner is
	// its work identity, the incarnation this install and this run.
	host := application.HostIdentity{Owner: madeWorkIdentity(configPath, registrations), AgentID: installID, Incarnation: hex.EncodeToString(runToken[:]), Hostname: hostname}
	if sessionCeremony != nil {
		sessionCeremony.Host = host
	}
	if ceremonies != nil {
		ceremonies.Host, ceremonies.Roles = host, ceremonyhost.RoleOf
	}
	var kmpMemory *ceremonyhost.Memory
	if hasKMP {
		memory := ceremonyhost.Memory{Tools: runner}
		kmpMemory = &memory
		sessionCeremony.Identity = &application.MemoryIdentity{Recall: memory, UserAbout: userAbout(getenv)}
	}
	if ceremonies != nil {
		sessionCeremony.Engine = ceremonies.Engine
		if journal, ok := ceremonies.Memory.(application.JournalPort); ok {
			sessionCeremony.Journal = journal
		}
		if judge != nil {
			// Jev decides what each turn settled (decision D5).
			compose.SettleWith(sessionCeremony, judge)
		}
		for _, line := range []string{
			ensureWorkGrant(ctx, &madesetup.Preparer{ConfigPath: configPath, Getenv: getenv, Store: &configStore}, filepath.Join(stateBase, "axlr", "made-grant"), madesetup.WorkGrantFor(madeWorkIdentity(configPath, registrations))),
			prepareSessionDefinition(ctx, ceremonies.Engine, &madesetup.Preparer{ConfigPath: configPath, Getenv: getenv, Store: &configStore}),
			sweepAbandonedSessions(ctx, sessionCeremony, store, workspace, consoleSessionID(session, newID)),
		} {
			if line == "" {
				continue
			}
			level := diagnostics.AppInfo
			if startupTrouble.MatchString(line) {
				// The person sees trouble in the console, not only in the
				// log (review of 14 October 2026).
				level = diagnostics.AppWarn
				startupWarnings = append(startupWarnings, line)
			}
			if appLog != nil {
				appLog.Logf(level, "%s", line)
			}
		}
	}
	repairPolicy := application.RepairPolicy{AutoMerge: repairConfiguration.AutoMerge, WatchDeadline: time.Duration(repairConfiguration.WatchMinutes) * time.Minute}
	if ceremonies != nil {
		ceremonies.Files = ceremonyhost.Files{Tools: runner}
		ceremonies.Reviewer = ceremonyhost.Reviewer{Models: models, Model: settings.ReviewerModel}
		ceremonies.Approver = &madesetup.Approver{ConfigPath: configPath, Getenv: getenv}
		ceremonies.Forge = ceremonyhost.Forge{Checks: ceremonyhost.Checks{Tools: runner}}
		ceremonies.RepairPolicy = repairPolicy
	}
	// Self-repair: the agent of any session may ask the console to repair
	// AXLR in a separate session rooted in a fresh clone. The coordinator
	// exists whenever MADE is connected; without it the host tool refuses
	// with the reason.
	var repairs *application.SelfRepair
	if ceremonies != nil {
		registry, err := storage.NewRepairRegistry(filepath.Join(stateBase, "axlr", "repairs.json"))
		if err != nil {
			return fail(err)
		}
		repairsDirectory := repairConfiguration.Directory
		if repairsDirectory == "" {
			repairsDirectory = filepath.Join(dataBase, "axlr", "repairs")
		}
		// A clone started from a running console writes its progress to
		// the app log only: on 16 October 2026 "axlr-tui: cloning …" was
		// drawn over the /jobs panel.
		var cloneProgress io.Writer = io.Discard
		if appLog != nil {
			cloneProgress = appLog.Writer(diagnostics.AppInfo, "")
		}
		repairs = &application.SelfRepair{
			Registry:  registry,
			Clones:    repairclone.Preparer{Repairs: repairsDirectory, Env: compose.ExecEnvironment(getenv), Stderr: cloneProgress},
			Workbench: repairWorkbenches{env: compose.ExecEnvironment(getenv), manager: manager, registrations: registrations, labels: sessionLabels, models: models, windows: locals.Windows, store: loggedStore, trace: trace, validator: validator, approval: approvalSettings, profiles: pluginManager.Profiles, catalog: axlrCatalog, configPath: configPath, getenv: getenv, reviewerModel: settings.ReviewerModel, policy: repairPolicy, autonomous: repairConfiguration.AutonomousLocal(), calibration: calibration, turnToolCalls: settings.TurnToolCalls, sandbox: sandbox, usage: store, maxSessionUSD: settings.MaxSessionUSD, appLog: appLog},
			Store:     loggedStore,
			Engine:    ceremonies.Engine,
			Settings:  application.RepairSettings{Repository: repairConfiguration.Repository, About: repairConfiguration.About, Directory: repairsDirectory, MaxAttempts: repairConfiguration.MaxAttempts, MaxActive: settings.JobsConfiguration().MaxActive, Watch: repairPolicy.WatchDeadline},
			Forge:     ceremonies.Forge,
			Build:     buildinfo.Version,
			// The repaired console is built once its checks are green and
			// installed over this one on request (repair.install: after
			// the merge, without asking).
			Candidates:  repairBuilder(getenv),
			AutoInstall: repairConfiguration.Install,
			RunToken:    hex.EncodeToString(runToken[:]),
			Liveness:    runLock,
			Lifetime:    ctx,
		}
		if err := repairs.Reconcile(ctx); err != nil {
			fmt.Fprintln(stderr, "axlr-tui: repair registry:", err)
		}
		defer repairs.Close()
	}
	// Plans: an approved plan runs its tasks in fresh worker sessions rooted
	// at the workspace, one after another, and a sync after each wave.
	var planRunner *application.PlanRunner
	var planPanel terminal.PlanPanelPort
	if ceremonies != nil && ceremonies.Plans != nil {
		benches := planWorkbenches{repairWorkbenches{env: compose.ExecEnvironment(getenv), manager: manager, registrations: registrations, labels: sessionLabels, models: models, windows: locals.Windows, store: loggedStore, trace: trace, validator: validator, approval: approvalSettings, profiles: pluginManager.Profiles, catalog: axlrCatalog, configPath: configPath, getenv: getenv, reviewerModel: settings.ReviewerModel, policy: repairPolicy, plans: ceremonies.Plans, compact: ceremonies.Compact, calibration: calibration, turnToolCalls: settings.TurnToolCalls, sandbox: sandbox, usage: store, maxSessionUSD: settings.MaxSessionUSD, appLog: appLog}}
		planRunner = &application.PlanRunner{Plans: ceremonies.Plans, Store: loggedStore, Workbench: benches, Usage: store, RunToken: hex.EncodeToString(runToken[:]), Liveness: runLock, Lifetime: ctx}
		if err := planRunner.Reconcile(ctx); err != nil {
			fmt.Fprintln(stderr, "axlr-tui: plan registry:", err)
		}
		defer planRunner.Close()
		ceremonies.Starter = planRunner
		planPanel = planRunner
	}
	continuation := application.ContinueTurnUseCase{Engines: ceremonyhost.Guidance{}, Validation: validator, Models: models, Windows: locals.Windows, Judge: judge, Store: loggedStore, Diagnostics: trace, PluginGuidance: axlrCatalog.Guidance, PluginSkills: axlrCatalog, SessionLabels: sessionLabels, Ceremonies: ceremonies, Session: sessionCeremony, Calibration: calibration, Language: string(locale), ExecGuidance: compose.SandboxGuidance(sandbox)}
	continuation.Logs = logReader(appLog)
	continuation.Log = leveledLogger(appLog)
	continuation.ToolCalls = toolCallLog(appLog)
	// The usage ledger, the context cap and its successors, forged and
	// catalog tools and the memory tools: what the service equips too.
	_, hasMemoryTools := activeEngineCommands["kmp"]
	toolCatalogUseCase, err := compose.Equip(&continuation, compose.Equipment{
		Settings: settings, State: filepath.Join(stateBase, "axlr"), Store: loggedStore, Usage: store, Receipts: store, Labels: sessionLabels, About: kmp.bundleAbout(),
		Windows: locals.Windows, Tools: runner, Memory: hasMemoryTools, Routing: compose.NewModelRouting(locals, key != "", remoteCatalog),
		Note: func(line string) { fmt.Fprintln(stderr, "axlr-tui:", line) },
	})
	if err != nil {
		return fail(err)
	}
	var notices application.RepairNoticesPort
	if repairs != nil {
		continuation.SelfRepair = repairs
		notices = repairs
	}
	// shown is the session on screen when the console ends: the one it
	// opened, or the one the person had switched to when they quit.
	var shown domain.SessionState
	if session != nil {
		shown = session.Export()
	}
	launchSettings := settings
	deps := terminal.Dependencies{
		Context: ctx,
		LaunchSettingsChanged: func(ctx context.Context) []string {
			now, err := settingsStore.Load(ctx)
			if err != nil {
				return nil
			}
			return storage.LaunchSettingsChanged(launchSettings, now)
		},
		Diagnostics:             trace,
		Plugins:                 pluginManager,
		InstalledPlugins:        axlrCatalog,
		ToolCatalog:             toolCatalogUseCase,
		SkillCatalog:            catalogSkillsUseCase(catalogSkills, workspace),
		EngineUpdates:           &engineupdate.Updater{Configuration: &configStore, Root: filepath.Join(dataBase, "axlr", "engines"), ActiveCommands: activeEngineCommands, Install: &enginesetup.Installer{Configuration: &configStore, Getenv: getenv, KMPApproval: "auto", MADEApproval: "auto", PrepareMADE: (&madesetup.Preparer{ConfigPath: configPath, Getenv: getenv, Store: &configStore}).Prepare}},
		OrchestratorPreparation: &madesetup.Preparer{ConfigPath: configPath, Getenv: getenv, Store: &configStore},
		Models:                  application.ListModelsUseCase{Catalog: localmodels.Catalog{Local: locals.Available, Remote: remoteCatalog}, Diagnostics: trace},
		ModelPreference:         preferences,
		SessionLabels:           sessionLabels,
		ModelFavorites:          settingsStore.ModelFavorites(),
		UIPreferenceStore:       uiStore,
		UIPreferences:           uiPreferences,
		ApprovalSettings:        approvalSettings,
		Locale:                  locale,
		Create:                  application.CreateSessionUseCase{Store: loggedStore, Labels: sessionLabels, About: kmp.bundleAbout()},
		Leave:                   sessionCeremony.Leave,
		Change:                  application.ChangeSessionModelUseCase{Store: loggedStore},
		Workspace:               workspace,
		NewSessionID:            newID,
		Start:                   application.StartTurnUseCase{Catalog: axlr.ToolCatalog{Plugins: manager, Diagnostics: trace, Profiles: pluginManager.Profiles, RequireWhy: true, Surfaces: ceremonyhost.Surface}, Store: loggedStore, Continue: continuation, Tools: runner, Approval: approvalSettings, Notices: notices},
		Resolve:                 application.ResolveToolUseCase{Validation: validator, Tools: runner, Approval: approvalSettings, Store: loggedStore, Continue: continuation, Diagnostics: trace},
		Agent:                   application.AgentTurnUseCase{Continue: continuation, Tools: runner, Approval: approvalSettings},
		Store:                   loggedStore,
		DeleteSession:           store,
		SessionHeld:             store.HeldElsewhere,
		ExportFiles:             storage.ExportFiles{},
		Session:                 session,
		Monochrome:              getenv("NO_COLOR") != "" || getenv("TERM") == "dumb",
		InitialDraft:            initialDraft,
		Repairs:                 repairPanelPort(repairs),
		Plans:                   planPanel,
		Definitions:             ceremonyDefinitions(ceremonies),
		About:                   kmp.About,
		Memories:                kmp.Memories,
		MemoriesKnown:           kmp.Counted,
		PluginFailures:          pluginFailures(manager),
		EngineFacts:             engineFacts(kmp, hasKMP, host, ceremonies != nil),
		Jev:                     jevInfo(jev),
		LocalEndpoints:          locals.EndpointsByModel(),
		Usage:                   store,
		MaxSessionUSD:           settings.MaxSessionUSD,
		PromptCeiling:           continuation.ContextCap,
		GitState:                terminal.ReadGitState,
		Notify:                  settings.NotifyMode(),
		Sandbox:                 terminal.SandboxStatus{Mode: settings.ExecSandbox().Mode, Unavailable: sandboxUnavailable},
		Quit:                    func(state domain.SessionState) { shown = state },
		SessionBundles:          storage.SessionBundles{},
		Sessions:                store,
		Hostname:                hostname,
	}
	if *execFlag != "" || *decideFlag != "" {
		// One prompt without the console: the loop the repairs' workers run,
		// under the approvals --approve allows. --decide takes the session's
		// pending call instead of a prompt.
		if heldElsewhere != "" {
			return fail(fmt.Errorf("session %s is open in another console", heldElsewhere))
		}
		if session == nil {
			return fail(errors.New("--exec needs a model: pass --model, set model in settings.json, or name a --session"))
		}
		if session.Mode() != execWorkMode && (*modeFlag != "" || !resuming) {
			if err := session.SetMode(execWorkMode); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if *policyFlag != "" {
			// The execution's policy is the session's from now on: this
			// run's calls and every later turn or decision apply it.
			executionPolicy, err := readExecPolicy(*policyFlag)
			if err != nil {
				return fail(err)
			}
			if err := session.SetPolicy(executionPolicy); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if *budgetFlag != "" {
			// The execution begins now: its seconds count from here, and a
			// session with history of its own counts requests, calls and
			// cost from here (docs/runtime-contract.md).
			budget, err := readExecBudget(*budgetFlag)
			if err != nil {
				return fail(err)
			}
			ledger, err := store.LoadUsage(ctx, session.ID())
			if err != nil {
				return fail(fmt.Errorf("--budget: the session's usage cannot be read: %w", err))
			}
			if err := session.SetBudget(budget, time.Now(), ledger); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if execCorrelation != nil {
			if err := session.SetCorrelation(*execCorrelation); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if execSandbox != nil {
			// The execution's sandbox is the session's from now on: this
			// run's commands and every later turn's or decision's.
			if err := session.SetSandbox(*execSandbox); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if execSkills != nil {
			// The execution's skills are the session's from now on,
			// resolved against what is installed: an execution never
			// installs.
			pins, err := application.ResolveSkillPins(ctx, catalogSkills.Store, execSkills)
			if err != nil {
				return fail(err)
			}
			if err := session.SetSkills(pins); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if skills, pinned := session.Skills(); pinned {
			// A pinned version removed since ends the run here too.
			how, err := checkPinnedSkills(ctx, catalogSkills.Store, skills)
			if err != nil {
				return fail(err)
			}
			fmt.Fprintln(stderr, "axlr-tui:", how)
		}
		if _, routed := session.Routing(); execRouting != nil && (!execRoutingDefault || !routed) {
			// The execution's routing is the session's from now on: this
			// run's requests and every later turn's or decision's.
			if err := session.SetRouting(*execRouting); err != nil {
				return fail(err)
			}
			if err := loggedStore.Save(ctx, *session); err != nil {
				return fail(err)
			}
		}
		if routing, routed := session.Routing(); routed {
			fmt.Fprintln(stderr, "axlr-tui:", execRoutingLine(routing))
			if judge != nil && session.KeepsRequestsOnHost() {
				// Jev answers off this machine, through OpenRouter or at
				// TypeSafe: a routing that keeps every request on this
				// machine keeps the turn from it too.
				fmt.Fprintln(stderr, "axlr-tui: Jev is off for this execution: its routing allows no remote provider")
			}
		}
		if sandbox, confined := session.Sandbox(); confined {
			// A sandbox this host cannot give ends the run here, before
			// its first request: never a weaker one.
			how, err := sandboxes.Probe(ctx, sandbox)
			if err != nil {
				return fail(fmt.Errorf("the execution's sandbox is unavailable here: %w", err))
			}
			fmt.Fprintln(stderr, "axlr-tui:", how)
		}
		policy := execPolicy{next: approvalSettings, level: execApproval}
		start, agent, resolve := deps.Start, deps.Agent, deps.Resolve
		start.Approval, agent.Approval, resolve.Approval = policy, policy, policy
		// No person reads each failure: a model repeating one ends the run.
		streak := settings.ExecToolFailureStreak()
		start.Continue.ToolFailureStreak, agent.Continue.ToolFailureStreak, resolve.Continue.ToolFailureStreak = streak, streak, streak
		var final domain.Session
		var code int
		var steer *execSteerFile
		if *steerFlag != "" {
			steer = newExecSteerFile(*steerFlag)
		}
		if planRunner != nil {
			ctx = withBackgroundWork(ctx, planRunner)
		}
		if judge != nil {
			ctx = withJudge(ctx, judge)
		}
		if *decideFlag != "" {
			final, code = execDecision(ctx, resolve, start, agent, store, *session, *callFlag, execDecided, steer, *jsonFlag, execOutput, stderr)
		} else {
			final, code = execTurn(ctx, start, agent, store, *session, *execFlag, steer, *jsonFlag, execOutput, stderr)
		}
		if sessionCeremony != nil {
			_ = sessionCeremony.Close(context.WithoutCancel(ctx), &final, "exit")
		}
		appLog.Logf(diagnostics.AppInfo, "exec finished: session %s, exit %d", final.ID(), code)
		return code
	}
	if len(startupWarnings) > 0 {
		deps.StartupNotice = startupWarnings[0] + " · axlr-tui logs --level WARN"
	}
	if heldElsewhere != "" {
		notice := terminal.Translatef(locale, "notice.sessionHeldNew", string(heldElsewhere)[:8])
		if deps.StartupNotice != "" {
			notice += " · " + deps.StartupNotice
		}
		deps.StartupNotice = notice
	}
	if hasKMP && kmp.Save != nil {
		deps.MemoryBundle = memoryBundle(kmp.Save)
	}
	if hasKMP && kmp.Count != nil && kmp.Counted {
		deps.MemoryCount = memoryCounter(kmp.Count)
	}
	if kmpMemory != nil {
		deps.MemoryCompare, deps.MemoryForget = *kmpMemory, *kmpMemory
	}
	app := terminal.New(deps)
	defer app.Close()
	defer func() { printResumeHint(stderr, shown, store) }()
	defer func() {
		// The session's MADE instance closes with the console; the sidecar
		// keeps an interrupted turn's fence for a close that fails here.
		if sessionCeremony == nil || shown.ID == "" {
			return
		}
		if current, err := domain.RestoreSession(shown); err == nil {
			_ = sessionCeremony.Close(context.WithoutCancel(ctx), &current, "exit")
		}
	}()
	consoleSession := newID
	if session != nil {
		consoleSession = session.Export().ID
	}
	appLog.Logf(diagnostics.AppInfo, "console started: build %s, workspace %s, session %s", buildinfo.Version, workspacePath, consoleSession)
	defer appLog.Logf(diagnostics.AppInfo, "console stopped")
	if err = launch(app); err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
		return fail(err)
	}
	return 0
}

// printResumeHint tells the person how to come back to a session with
// messages, and what it has cost. On 10 October 2026 /exit left only the
// log, diagnostics and settings paths, and the 32-hex id --session needs
// was shown nowhere.
func printResumeHint(stderr io.Writer, state domain.SessionState, usage application.SessionUsagePort) {
	if state.ID == "" || len(state.Messages) == 0 {
		return
	}
	cost := ""
	if usage != nil {
		if ledger, err := usage.LoadUsage(context.Background(), state.ID); err == nil && ledger.CostRequests > 0 {
			cost = fmt.Sprintf(" (session cost %s)", terminal.FormatUSD(ledger.Cost))
		}
	}
	fmt.Fprintf(stderr, "axlr-tui: resume with: axlr-tui --session %s%s\n", state.ID, cost)
}

func pluginRegistrations(paths, selections []string, getenv func(string) string, modelKeys map[string]bool) ([]plugins.Registration, error) {
	environments := map[root.PluginID][]string{}
	for _, selection := range selections {
		rawID, variable, ok := strings.Cut(selection, ":")
		id, err := root.NewPluginID(rawID)
		name, source, assigned := strings.Cut(variable, "=")
		if !ok || err != nil || !assigned || !environmentName(name) || !environmentName(source) {
			return nil, errors.New("invalid --plugin-env-from; expected ID:KEY=HOST_ENV_VAR")
		}
		if source == "OPENROUTER_API_KEY" {
			return nil, errors.New("OpenRouter key cannot be passed to plugins")
		}
		if modelKeys[source] {
			return nil, fmt.Errorf("model key %s cannot be passed to plugins", source)
		}
		environments[id] = append(environments[id], name+"="+getenv(source))
	}
	result := make([]plugins.Registration, 0, len(paths))
	for _, path := range paths {
		manifest, err := plugins.LoadManifest(path)
		if err != nil {
			return nil, err
		}
		registration, err := plugins.NewRegistration(manifest, environments[manifest.ID])
		if err != nil {
			return nil, err
		}
		result = append(result, registration)
		delete(environments, manifest.ID)
	}
	if len(environments) != 0 {
		return nil, errors.New("--plugin-env-from names an unregistered plugin")
	}
	return result, nil
}
func environmentName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r != '_' && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// repairPanelPort hides a nil coordinator behind a nil interface, so the
// console shows no repairs panel without MADE.
func repairPanelPort(repairs *application.SelfRepair) terminal.RepairPanelPort {
	if repairs == nil {
		return nil
	}
	return repairs
}

// payloadSecrets lists the non-empty keys the payload recorder redacts.
// payloadParent is where a launch's payload directory goes: beside the trace,
// unless that is inside the workspace. Payloads hold whole requests, tool
// results included, so a model searching the workspace would read its own
// earlier requests and send them back, larger each time. The note says where
// they went instead, or that no place outside the workspace was found.
func payloadParent(workspace, tracePath string, getenv func(string) string) (string, string, error) {
	parent := filepath.Dir(tracePath)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", "", err
	}
	if !pathWithin(workspace, resolved) {
		return parent, "", nil
	}
	fallback, err := diagnostics.DefaultDirectory(getenv)
	if err != nil {
		return "", "", err
	}
	if resolvedFallback, err := filepath.EvalSymlinks(fallback); err != nil {
		return "", "", err
	} else if pathWithin(workspace, resolvedFallback) {
		return parent, "payloads are inside the workspace, where the model's tools can read them; use --trace-payloads=false or a workspace that does not contain the state directory", nil
	}
	return fallback, "the trace is inside the workspace; payloads go to " + fallback + " so the model's tools do not read them", nil
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func payloadSecrets(key string, local []string) []string {
	secrets := make([]string, 0, 1+len(local))
	for _, secret := range append([]string{key}, local...) {
		if secret != "" {
			secrets = append(secrets, secret)
		}
	}
	return secrets
}

// madeWorkIdentity is the identity the console's MADE registration works
// as, "" without a stdio made registration the console set up.
func madeWorkIdentity(configPath string, registrations []plugins.Registration) string {
	for _, registration := range registrations {
		if registration.Manifest.ID == "made" && registration.Manifest.Command != "" {
			return madesetup.WorkIdentity(configPath, registration.Env)
		}
	}
	return ""
}

// ceremonyDefinitions is the /ceremony port, nil without MADE.
func ceremonyDefinitions(ceremonies *application.CeremonyDriver) application.CeremonyDefinitionPort {
	if ceremonies == nil {
		return nil
	}
	return ceremonies.Definitions
}

// ensureEngines installs and connects the engines mcp.json lacks, both at
// auto, as /update does, and returns one line per engine for stderr.
func ensureEngines(ctx context.Context, configPath, root string, getenv func(string) string) []string {
	store := &storage.MCPConfigStore{Path: configPath}
	targets, err := store.EngineTargets(ctx)
	if err != nil {
		return []string{"engines: " + err.Error()}
	}
	connected := map[string]bool{}
	for _, target := range targets {
		connected[target.Engine] = true
	}
	if connected["kmp"] && connected["made"] {
		return nil
	}
	updater := &engineupdate.Updater{Configuration: store, Root: root, Install: &enginesetup.Installer{Configuration: store, Getenv: getenv, KMPApproval: "auto", MADEApproval: "auto", PrepareMADE: (&madesetup.Preparer{ConfigPath: configPath, Getenv: getenv, Store: store}).Prepare}}
	results, err := updater.Update(ctx)
	var lines []string
	for _, result := range results {
		switch result.Status {
		case "installed":
			lines = append(lines, fmt.Sprintf("%s %s installed and connected: %s", strings.ToUpper(result.Engine), result.Version, result.Detail))
		case "failed":
			lines = append(lines, fmt.Sprintf("%s could not be installed: %s", strings.ToUpper(result.Engine), result.Error))
		}
	}
	if err != nil {
		lines = append(lines, "engines: "+err.Error())
	}
	return lines
}

// missingEngines names the engines a configuration does not register.
func missingEngines(registrations []plugins.Registration) []string {
	connected := map[string]bool{}
	for _, registration := range registrations {
		connected[registration.Manifest.ID.String()] = true
	}
	var missing []string
	for _, engine := range []string{"KMP", "MADE"} {
		if !connected[strings.ToLower(engine)] {
			missing = append(missing, engine)
		}
	}
	return missing
}

// engineFacts are the lines /mcp shows under each engine (decision J1):
// KMP's store, how it was chosen, its about and the console's agent; MADE's
// work identity and grant.
func engineFacts(kmp kmpStore, hasKMP bool, host application.HostIdentity, hasMADE bool) map[string][]terminal.EngineFact {
	facts := map[string][]terminal.EngineFact{}
	if hasKMP {
		facts["kmp"] = []terminal.EngineFact{
			{Key: "mcp.store", Value: kmp.Selection.Path},
			{Key: "mcp.reason", Value: string(kmp.Selection.Reason), ValueKey: "mcp.reason." + string(kmp.Selection.Reason)},
			{Key: "mcp.about", Value: kmp.About},
			{Key: "mcp.identity", Value: "axlr:" + host.AgentID, NoteKey: "mcp.identityNote"},
		}
	}
	if hasMADE {
		facts["made"] = []terminal.EngineFact{
			{Key: "mcp.identity", Value: host.Owner},
			{Key: "mcp.grant", Value: madesetup.WorkGrantFor(host.Owner)},
		}
		if host.Owner == "" {
			// The entry's trusted host is no work identity: there is no
			// grant to name, and the person reads why and what to do.
			facts["made"] = []terminal.EngineFact{{Key: "mcp.identity", ValueKey: "mcp.identityNone"}}
		}
	}
	return facts
}
