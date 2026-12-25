package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	zone "github.com/lrstanley/bubblezone/v2"
	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/application"
	"github.com/underpass-ai/AXLR/tui/domain"
)

type AppModel struct {
	deps       Dependencies
	lifetime   *lifecycle
	Header     Header
	Transcript Transcript
	Composer   Composer
	tokens     int
	// cached is the share, in percent, of the last request's prompt that the
	// provider read from its prompt cache; zero without a cache.
	cached int
	cost   costView
	Status StatusBar
	Layout Layout
	// AxlrInfo is the /axlr-info screen; axlrInfoGen numbers its openings
	// so a tick of an earlier one stops.
	AxlrInfo      AxlrInfo
	axlrInfoGen   uint64
	Theme         Theme
	UIPreferences domain.UIPreferences
	ThemePicker   ThemePicker
	Busy          bool
	// typedAt is when a key last changed the composer's text; an approval
	// card ignores letters typed right after it (see typingIntoCard).
	typedAt time.Time
	// cardShownAt is when the approval card on screen opened.
	cardShownAt      time.Time
	Approval         ApprovalDialog
	SearchBox        SearchBox
	Palette          ActionPalette
	Picker           SessionPicker
	Models           ModelPicker
	Plugins          PluginPanel
	InstalledPlugins InstalledPlugins
	Changes          ChangeViewer
	memoryActive     bool
	slashSelected    int
	slashTop         int
	// lastClick, lastClickAt and clickCount tell a double or triple click
	// on the transcript from separate clicks.
	lastClick           Selection
	lastClickAt         time.Time
	clickCount          int
	providerWaiting     bool
	providerWaitStarted time.Time
	waitTickScheduled   bool
	activitySpinner     spinner.Model
	spinnerScheduled    bool
	toolExecuting       bool
	// executingCall is the call toolExecuting speaks of.
	executingCall root.ToolCallID
	toolStarted   time.Time
	toolName      string
	// toolCallName and toolCallBytes describe the tool call being streamed.
	toolCallName  string
	toolCallBytes int
	// toolCallStarted is when the current call's first progress arrived,
	// for the elapsed time the footer shows while it streams.
	toolCallStarted time.Time
	// reasoningBytes is how much the model has reasoned in the request
	// that streams, for the footer's "Model is reasoning · 3.1 KB".
	reasoningBytes int
	// reasoningTail is the end of the reasoning text the model streamed in
	// the request, shown dim under the conversation while it thinks.
	reasoningTail     string
	updatingBatch     bool
	operationID       uint64
	operationMessages int
	streamMessages    int
	streamPending     bool
	draftOperationID  uint64
	Help              HelpOverlay
	Info              Transcript
	IncidentCard      IncidentCard
	RepairPanel       RepairPanel
	PlanPanel         PlanPanel
	JobsPanel         JobsPanel
	overlay           ControlIntent
	draft             string
	submittedPrompt   string
	submittedAt       int
	// sending is the turn sent or continued that has not reported its state
	// yet; see turn_sending.go.
	sending       uint64
	unsentPrompts []string
	// steer holds what the person wrote while the operation ran; the running
	// turn takes it after a tool step, or it starts the next turn.
	steer *steerQueue
	// pendingPlanOutcomes are finished plans of the open session whose
	// outcome waits for the session to be between turns.
	pendingPlanOutcomes []domain.PlanRecord
	// steerCancelled marks the operation the console stopped for a queued
	// message, so its cancellation is not reported as an error.
	steerCancelled uint64
	promptHistory  []string
	// commandHistory is the slash commands typed in this console, which ↑
	// recalls after the session's prompts.
	commandHistory []string
	historyIndex   int
	historyDraft   string
	events         <-chan tea.Msg
	cancel         context.CancelFunc
	zones          *zone.Manager
	prefix         string

	// closedCancelled marks the operation stopped because the person closed
	// its panel (the model picker while it loads); likewise not an error.
	closedCancelled uint64
	// catalogOperation is the model picker's catalog load, the only
	// operation closing the picker may cancel.
	catalogOperation uint64
	// exitCancelled is the operation /exit cancelled; its end says how to
	// quit instead of a bare "Cancelled".
	exitCancelled uint64
	// queueReturned is the operation whose Esc put the queued message back
	// in the composer; its end says so.
	queueReturned uint64
	// pastes are the long pastes the composer shows as tokens; pasted holds
	// every long paste sent from this console, which the conversation
	// folds.
	pastes []pastedText
	pasted map[string]bool
	// natural is /natural-writing (natural_writing.go).
	natural naturalWriting
	// mention is the @ menu of workspace files.
	mention mentionState
	// failures are errors of operations that ended while a message was
	// queued; the conversation shows them until the person's next message.
	failures []string
	// quitArmedAt is when an idle Ctrl+C asked for a second one to quit,
	// zero when none waits; quitArm tells its disarming tick from older ones.
	quitArmedAt time.Time
	quitArm     uint64
	// cancelledAt is one more than the number of messages when the person's
	// Esc stopped a turn (zero for none): the conversation marks it until a
	// message follows or another operation runs.
	cancelledAt int
	// turnStarted is when the running turn began; see turn_clock.go.
	turnStarted time.Time
	// failureOperation records a failed turn's console line; its end keeps
	// the footer's error.
	failureOperation uint64
	// allowed holds the commands allowed with S for the session on screen.
	allowed *commandAllows
	// denying is set while the card asks for the reason of a denial, typed
	// in denyInput; see approval_deny_reason.go.
	denying   bool
	denyInput textinput.Model
	// restoreOperation is a restore from Ctrl+D or /undo; its end says what
	// went back. undoAsking waits for the key that answers /undo.
	restoreOperation uint64
	undoAsking       bool
	// undoTurn is the earlier turn /undo asks to undo, 0 for the last.
	undoTurn int
	// undoRefs are the memories the turn /undo asks about recorded.
	undoRefs []string
	// toolsStaged is the catalog tool /tools staged, waiting for the y
	// toolsAsking asks for; toolsQueue is what /tools update installs next.
	toolsStaged *application.StagedTool
	toolsAsking bool
	toolsQueue  []string
	// skillsStaged is the catalog skill /skills staged, waiting for the y
	// skillsAsking asks for.
	skillsStaged *application.StagedSkill
	skillsAsking bool
	// Tools is the /tools browser, shown in place of m.Info while
	// toolsBrowsing; toolsReturn brings it back after an install it began.
	Tools         ToolsBrowser
	toolsBrowsing bool
	toolsReturn   bool
	// publishDraft is the tool /tools publish is reading, publishAsking
	// the catalog field the composer answers, publishBundle the signed
	// upload waiting for y, publishLog the run's panel lines; publishGen
	// numbers the runs so a stale poll is dropped (tools_publish.go).
	publishDraft    *application.PublishDraft
	publishAsking   string
	publishBundle   *application.PublishBundle
	publishLog      []string
	publishGen      uint64
	publishDeadline time.Time
	// installStaged is the model's pending axlr_install_tool call staged
	// for its card (installStagedCall names the call), or why it was not.
	installStaged     *application.StagedTool
	installStagedCall root.ToolCallID
	installStageErr   error
	// initialStage stages a pending install found at launch; Init runs it.
	initialStage tea.Cmd
	// noticeAt is when the footer's notice was raised; lastingNotice is a
	// notice no time ends (see footer_notice.go).
	noticeAt      time.Time
	lastingNotice string
	// turnCosts are the finished turns' usage by the number of messages
	// each ended after, drawn under them; turnLog the last ones, for
	// /usage. Both are this console's, from the ledger's totals.
	turnCosts map[int]turnUsage
	turnLog   []turnUsage
	// bottomLines is how long the conversation was when it last showed its
	// bottom; see scroll_pill.go.
	bottomLines int
	// Notifications and the terminal's title; see notify.go. turnDone
	// marks a long turn that just ended; titleLabel is the session's title.
	turnDone      bool
	lastAttention string
	titleReady    bool
	titleLabel    string
	quitting      bool
}

// turnRunning reports whether the busy operation is a turn, which takes a
// queued message; other operations (updates, lists, preparation) do not.
// quit ends the console and hands the session it showed to deps.Quit.
func (m AppModel) quit() (tea.Model, tea.Cmd) {
	m.zones.Close()
	if m.deps.Quit != nil {
		m.deps.Quit(m.Header.State)
	}
	m.quitting = true
	if m.titleReady {
		// The title the console found comes back.
		return m, tea.Sequence(tea.Raw(titleRestore), tea.Quit)
	}
	return m, tea.Quit
}

func (m AppModel) turnRunning() bool {
	return m.submittedPrompt != "" || m.Header.State.Status == domain.StatusStreaming || m.Header.State.Status == domain.StatusApproval || m.toolExecuting || m.providerWaiting
}

func assistantInMessages(messages []root.Message, start int) bool {
	for i := len(messages) - 1; i >= start; i-- {
		if messages[i].Role == root.RoleAssistant {
			return true
		}
	}
	return false
}

var _ tea.Model = AppModel{}

func New(deps Dependencies) AppModel {
	if deps.Locale != Spanish {
		deps.Locale = English
	}
	deps.Monochrome = deps.Monochrome || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
	if deps.UIPreferences.Theme == "" {
		deps.UIPreferences = domain.DefaultUIPreferences()
	}
	parent := deps.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	z := zone.New()
	m := AppModel{lifetime: &lifecycle{ctx: ctx, cancel: cancel}, deps: deps, UIPreferences: deps.UIPreferences, Theme: Theme{ID: deps.UIPreferences.Theme, Icons: deps.UIPreferences.Icons, Locale: deps.Locale, Monochrome: deps.Monochrome}, Composer: NewComposer(deps.Monochrome, deps.Locale), Transcript: NewTranscript(), Plugins: NewPluginPanel(), InstalledPlugins: NewInstalledPlugins(), activitySpinner: spinner.New(spinner.WithSpinner(spinner.Spinner{Frames: []string{"◐", "◓", "◑", "◒"}, FPS: 125 * time.Millisecond})), zones: z, prefix: z.NewPrefix(), steer: &steerQueue{}, pasted: map[string]bool{}}
	m.Header.About, m.Header.Memories, m.Header.MemoriesKnown = deps.About, deps.Memories, deps.MemoriesKnown
	m.Plugins.Facts = deps.EngineFacts
	for engine := range deps.EngineFacts {
		m.Header.Engines = append(m.Header.Engines, singleLine(engine))
	}
	for _, fact := range deps.EngineFacts["made"] {
		// The MADE entry names no work identity (engineFacts).
		m.Header.MADEUnprepared = m.Header.MADEUnprepared || fact.ValueKey == "mcp.identityNone"
	}
	sort.Strings(m.Header.Engines)
	m.withCommandAllows()
	m.Composer.ApplyTheme(m.Theme)
	m.Changes = NewChangeViewer()
	m.Changes.Theme = m.Theme
	m.Composer.Input.Placeholder = m.Theme.T("composer.placeholder")
	m.Transcript.Gutter = 2
	m.Models.Theme = m.Theme
	m.Models.Input.Prompt = m.Theme.T("common.searchPrompt")
	m.Plugins.Theme = m.Theme
	m.InstalledPlugins.Theme = m.Theme
	m.Plugins.Search.Placeholder = m.Theme.T("plugins.searchPlaceholder")
	if deps.Session != nil {
		m.Header.State = deps.Session.Export()
	}
	m.resetPromptHistory()
	if m.Header.State.ID == "" {
		m.Header.State.Workspace = deps.Workspace
	}
	m.loadTitleLabel()
	m.Header.SandboxOff = deps.Sandbox.Off()
	m.Help.Notice = deps.Sandbox.sandboxInfo(m.Theme)
	m.Status.State = m.Header.State.Status
	m.Status.Locale = m.Theme.Locale
	if deps.ApprovalSettings != nil {
		m.Status.Autonomous = deps.ApprovalSettings.Autonomous()
	}
	if deps.StartupNotice != "" {
		m.Status.Notice = deps.StartupNotice
	}
	if deps.InitialDraft != "" {
		m.Composer.Input.SetValue(deps.InitialDraft)
	}
	m.refreshTranscript()
	m.syncApproval()
	// A session reopened on a pending install stages it for its card.
	m.initialStage = m.stageInstallCard()
	m = m.loadRepairs().loadPlans().loadUsage()
	return m.queueUnreportedPlans()
}
func (m AppModel) Init() tea.Cmd {
	repairs := m.subscribeRepairs()
	if m.initialStage != nil {
		repairs = tea.Batch(repairs, m.initialStage)
	}
	if plans := m.subscribePlans(); plans != nil {
		repairs = tea.Batch(repairs, plans)
	}
	if len(m.pendingPlanOutcomes) > 0 {
		repairs = tea.Batch(func() tea.Msg { return planOutcomesMsg{} }, repairs)
	}
	if git := m.readGitState(); git != nil {
		repairs = tea.Batch(repairs, git)
	}
	if m.Header.About != m.deps.About {
		// The session's about is not the launch's the start counted.
		repairs = tea.Batch(repairs, m.countMemories())
	}
	if os.Getenv("TERM") != "dumb" {
		repairs = tea.Batch(repairs, startTitle())
	}
	repairs = tea.Batch(repairs, nextNoticeTick())
	if m.Theme.Monochrome {
		return repairs
	}
	if repairs == nil {
		return tea.RequestBackgroundColor
	}
	return tea.Batch(tea.RequestBackgroundColor, repairs)
}

// Update handles a message, then rings and sets the terminal's title as
// what it changed asks.
func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(noticeTick); ok {
		// Every two seconds while idle: no trace span, nothing to signal.
		return m.noticeTicked()
	}
	before := m.footerBefore()
	next, cmd := m.handle(msg)
	return next.(AppModel).settleFooter(before, msg).signal(cmd)
}

func (m AppModel) handle(msg tea.Msg) (tea.Model, tea.Cmd) {
	_, span := application.StartDiagnosticSpan(m.deps.Context, m.deps.Diagnostics, application.DiagnosticActionUpdate, application.DiagnosticEvent{OperationID: m.operationID})
	defer span.End(application.DiagnosticErrorNone)
	if _, ok := msg.(tea.KeyPressMsg); ok && m.typing() {
		// A key during a typed paste finishes it and does nothing else:
		// Enter does not send, Esc cancels nothing.
		return m.finishTyping(), nil
	}
	if _, ok := msg.(tea.MouseClickMsg); ok && m.typing() {
		// A click finishes it too and then does what it does: a click on
		// send sends the whole paste.
		m = m.finishTyping()
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && m.undoAsking {
		return m.answerUndo(k)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && m.toolsAsking {
		return m.answerTools(k)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && m.skillsAsking {
		return m.answerSkills(k)
	}
	if k, ok := msg.(tea.KeyPressMsg); ok && m.publishAsking != "" {
		if next, cmd, handled := m.publishFieldKey(k); handled {
			return next, cmd
		}
	}
	if next, cmd, handled := m.navigation(msg); handled {
		return next, cmd
	}
	switch v := msg.(type) {
	case tea.BackgroundColorMsg:
		m.Theme.Light = !v.IsDark()
		m.applyUIPreferences(m.UIPreferences)
		return m, nil
	case planEventMsg:
		m = m.loadPlans()
		m = m.refreshPlanPanel()
		m = m.queuePlanOutcomes(v.Plan)
		record := m.recordPlanOutcomes()
		return m, tea.Batch(record, m.subscribePlans())
	case planOutcomesMsg:
		return m, m.recordPlanOutcomes()
	case publishPollMsg:
		return m.applyPublishPoll(v)
	case publishRetryMsg:
		if v.gen != m.publishGen || m.publishBundle == nil {
			return m, nil
		}
		if m.Busy {
			// Another operation holds the console: the retry waits for it.
			return m, tea.Tick(publishPollInterval, func(time.Time) tea.Msg { return v })
		}
		return m.uploadPublishBundle()
	case installStagedMsg:
		if v.call != m.installStagedCall {
			return m, nil
		}
		if v.err != nil {
			m.installStageErr = v.err
		} else {
			staged := v.staged
			m.installStaged = &staged
		}
		m.applyInstallCard()
		return m, nil
	case repairEventMsg:
		// A repair session changed: reread the registry, redraw the panel,
		// open it when a decision waits and nothing else is on screen, and
		// keep listening.
		m = m.loadRepairs()
		m = m.refreshRepairPanel()
		m = m.autoOpenRepairPanel()
		return m, m.subscribeRepairs()
	case jobsMsg:
		return m.jobsResult(v), nil
	case editorDone:
		return m.editorResult(v), nil
	case workspaceFilesMsg:
		return m.filesLoaded(v), nil
	case titleReadyMsg:
		m.titleReady = true
		return m, nil
	case gitStateMsg:
		if v.Workspace == m.Header.State.Workspace {
			m.Header.Git = nil
			if v.Err == nil {
				state := v.State
				m.Header.Git = &state
			}
		}
		return m, nil
	case quitDisarm:
		if v.arm == m.quitArm && !m.quitArmedAt.IsZero() {
			m.quitArmedAt = time.Time{}
			if m.Status.Notice == m.Theme.T("notice.quitAgain") {
				m.Status.Notice = ""
			}
		}
		return m, nil
	case providerWaitTick:
		if v.OperationID != m.operationID || !m.Busy {
			return m, nil
		}
		m.waitTickScheduled = false
		cmd := m.waitingCommand(nil)
		return m, cmd
	case axlrInfoTick, axlrInfoVersions:
		next, cmd, _ := m.axlrInfoUpdate(msg)
		return next, cmd
	case providerAnimationTick:
		if v.OperationID != m.operationID || !m.Busy {
			return m, nil
		}
		m.spinnerScheduled = false
		if !m.providerWaiting && !m.toolExecuting {
			return m, nil
		}
		m.activitySpinner, _ = m.activitySpinner.Update(v.Tick)
		return m, m.waitingCommand(nil)
	case operationBatch:
		outerBatch := m.updatingBatch
		m.updatingBatch = true
		var cmd tea.Cmd
		for _, item := range v.Messages {
			var next tea.Model
			next, cmd = m.Update(item)
			m = next.(AppModel)
		}
		m.updatingBatch = outerBatch
		cmd = m.waitingCommand(cmd)
		return m, cmd
	case tea.WindowSizeMsg:
		m.record(application.DiagnosticEvent{Stage: application.DiagnosticResize, Width: v.Width, Height: v.Height})
		m.Layout = NewLayout(v.Width, v.Height)
		m.sizeTools()
		if m.overlay == "models" {
			m.Models.Input.SetWidth(max(1, v.Width-9))
			m.Models.pageSize = max(1, v.Height-7)
			m.Models.ensureVisible()
		}
		m.Plugins.Resize(v.Width, v.Height-2)
		m.Changes.Resize(v.Width, v.Height-1)
		m.InstalledPlugins.Resize(v.Width, v.Height-2)
		offset, bottom := m.Transcript.Viewport.YOffset(), m.Transcript.Viewport.AtBottom()
		m.clearSelection()
		m.Transcript.SetWidth(max(1, m.Layout.TranscriptWidth-2*m.Transcript.Gutter))
		m.Transcript.Viewport.SetHeight(m.Layout.BodyHeight)
		if bottom {
			// Rewrapping changes the line count; keep the latest turn in view.
			m.Transcript.Viewport.GotoBottom()
		} else {
			m.Transcript.Viewport.SetYOffset(offset)
		}
		// Rewrapped lines are not new ones.
		m.bottomLines = m.Transcript.VisualLineCount()
		m.Composer.Input.SetWidth(max(1, v.Width))
		m.resizeComposer()
		m.SearchBox.Input.SetWidth(max(1, v.Width-18))
		m.SearchBox.Input.SetCursor(m.SearchBox.Input.Position())
		m.sizeApproval()
		infoWidth, infoHeight := OverlayBodySize(v.Width, v.Height-1)
		if m.overlay == "incident" || m.overlay == "repairs" || m.overlay == "plans" {
			// These panels keep two rows under their content for the
			// reason input, as when they opened.
			infoHeight = max(1, infoHeight-2)
		}
		m.Info.SetWidth(infoWidth)
		m.Info.Viewport.SetHeight(infoHeight)
		m.Transcript.ApplyTheme(m.Theme)
		m.refreshSearch()
		m = m.autoOpenIncidentCard()
		m = m.autoOpenRepairPanel()
		return m, nil
	case application.Event:
		m.record(application.DiagnosticEvent{Stage: application.DiagnosticEventConsumed, Chunks: 1, Bytes: len(v.Text)})
		m.sentEvent(v)
		if v.Kind == application.EventSession && v.Snapshot != nil {
			m.providerWaiting = false
			m.toolExecuting = false
			m.Header.State = *v.Snapshot
			m.draft = ""
			m.draftOperationID = 0
			m.refreshTranscript()
		}
		if v.Kind == application.EventToolExecutionStarted {
			m.providerWaiting = false
			m.toolExecuting = true
			m.toolStarted = time.Now()
			m.toolName = singleLine(string(v.Tool.Call.Name))
			m.executingCall = v.Tool.Call.ID
			m.memoryActive = v.Memory
			m.refreshTranscript()
		}
		if v.Kind == application.EventStreamStart {
			// An ordinary turn takes the queued message itself before this
			// request; a ceremony step is never steered, so it stops here.
			if m.Header.State.Ceremony != nil && m.steer.Peek() != "" && m.cancel != nil {
				m.steerCancelled = m.operationID
				m.record(application.DiagnosticEvent{Stage: application.DiagnosticSteerCancelled, Bytes: len(m.steer.Peek())})
				m.cancel()
			}
			m.toolExecuting = false
			m.toolCallName, m.toolCallBytes, m.toolCallStarted = "", 0, time.Time{}
			m.Status.Phase = domain.ProviderWaiting
			m.providerWaiting = true
			m.providerWaitStarted = time.Now()
			m.memoryActive = false
			m.streamMessages = v.MessageCount
			m.streamPending = true
			if m.draftOperationID == m.operationID {
				m.draft = ""
				m.draftOperationID = 0
			}
		}
		if v.Kind == application.EventTextDelta {
			m.providerWaiting = false
			m.toolExecuting = false
			if m.streamPending || (m.draftOperationID != 0 && m.draftOperationID != m.operationID) {
				m.draft = ""
			}
			m.streamPending = false
			m.draft += string(v.Text)
			m.draftOperationID = m.operationID
			m.refreshTranscript()
		}
		if v.Kind == application.EventProviderActivity && m.Busy && (m.streamPending || v.ProviderPhase == domain.ProviderToolCall) {
			m.Status.Phase = v.ProviderPhase
			m.providerWaiting = v.ProviderPhase != domain.ProviderContent
		}
		if v.Kind == application.EventReasoningProgress && m.Busy && m.streamPending {
			m.reasoningBytes = v.ReasoningBytes
			if v.ReasoningText != "" {
				m.reasoningTail = thinkingTail(m.reasoningTail + v.ReasoningText)
				m.refreshTranscript()
			}
		}
		if v.Kind == application.EventStreamStart || v.Kind == application.EventTextDelta || v.Kind == application.EventToolExecutionStarted {
			m.reasoningBytes = 0
			if m.reasoningTail != "" {
				m.reasoningTail = ""
				m.refreshTranscript()
			}
		}
		if v.Kind == application.EventToolCallProgress && m.Busy {
			if v.ToolCallBytes < m.toolCallBytes || (v.ToolCallName != "" && v.ToolCallName != m.toolCallName) {
				// A new call, including a second call to the same tool:
				// its clock starts with its first fragment.
				m.toolCallStarted = time.Now()
			}
			if v.ToolCallName != "" {
				m.toolCallName = singleLine(v.ToolCallName)
			}
			m.toolCallBytes = v.ToolCallBytes
		}
		if v.Kind == application.EventTextDelta || v.Kind == application.EventToolExecutionStarted {
			m.toolCallName, m.toolCallBytes, m.toolCallStarted = "", 0, time.Time{}
		}
		if v.Kind == application.EventState {
			m.Status.State = v.State
		}
		if v.Kind == application.EventContextCompacted {
			m.Status.Notice = m.Theme.T("notice.contextCompacted")
		}
		if v.SessionUsage != nil {
			m = m.observeUsage(*v.SessionUsage, v.BudgetWarning)
		}
		if v.Usage != nil {
			// The last request's prompt, against what the console lets a
			// prompt reach.
			m.tokens = v.Usage.PromptTokens
			m.cached = 0
			if v.Usage.PromptTokens > 0 {
				m.cached = 100 * v.Usage.CachedTokens / v.Usage.PromptTokens
			}
		}
		if m.events != nil {
			cmd := m.waitingCommand(readOperation(m.events))
			return m, cmd
		}
		cmd := m.waitingCommand(nil)
		return m, cmd
	case resubmitPrompt:
		// The successor session takes the prompt the capped one could not;
		// a draft the person was writing stays in the composer.
		draft := m.Composer.Input.Value()
		m.Composer.Input.SetValue(v.prompt)
		next, cmd := m.submitDraft()
		changed := next.(AppModel)
		if draft != "" && changed.Composer.Input.Value() == "" {
			changed.Composer.Input.SetValue(draft)
		}
		return changed, cmd
	case ceremonyArmMsg:
		return m.armCeremony(v.listed, v.arm)
	case memoryCounted:
		if v.about == m.Header.About {
			// Unknown means nothing is recorded under the about yet.
			m.Header.Memories, m.Header.MemoriesKnown = v.count, true
		}
		return m, nil
	case operationComplete:
		if v.ID != m.operationID || !m.Busy {
			return m, nil
		}
		if capped, ok := application.IsContextCap(v.Err); ok {
			// The context cap (decision D10): the turn stopped, the session
			// closed, and the prompt continues in the successor.
			if m.deps.Session != nil {
				*m.deps.Session = capped.Successor
			}
			v.Session, v.Err, v.Fresh = capped.Successor, nil, true
			queued := m.steer.Peek() != ""
			if queued {
				// A message queued meanwhile starts the successor's turn:
				// the capped prompt goes first in it, not behind it.
				m.steer.Restore(root.Text(capped.Prompt))
			}
			next, cmd := m.Update(v)
			changed := next.(AppModel)
			changed.Status.Notice = changed.Theme.Tf("notice.continued", capped.Tokens/1000, capped.Cap/1000, string(capped.Predecessor)[:8])
			if queued {
				return changed, cmd
			}
			prompt := capped.Prompt
			return changed, tea.Batch(cmd, func() tea.Msg { return resubmitPrompt{prompt: prompt} })
		}
		if !v.gitRead && m.turnRunning() {
			// A turn may have committed or switched branches: the header
			// reads the workspace's Git state again.
			v.gitRead = true
			next, cmd := m.Update(v)
			return next, tea.Batch(cmd, next.(AppModel).readGitState())
		}
		wasTurn := m.turnRunning()
		// followUp runs after this completion, on a settled console.
		var followUp tea.Cmd
		if m.cancel != nil {
			m.cancel()
		}
		m.cancel = nil
		m.events = nil
		m.Busy = false
		m.providerWaiting = false
		m.waitTickScheduled = false
		m.spinnerScheduled = false
		m.toolExecuting = false
		m.memoryActive = false
		m.toolCallName, m.toolCallBytes, m.toolCallStarted = "", 0, time.Time{}
		if v.Session.Export().ID != "" {
			if m.deps.Session == nil {
				m.deps.Session = new(domain.Session)
			}
			*m.deps.Session = v.Session
		}
		oldID := m.Header.State.ID
		if v.Session.Export().ID != "" {
			m.Header.State = v.Session.Export()
		}
		if v.PluginApproval != nil {
			for i := range m.Plugins.Items {
				if m.Plugins.Items[i].Profile.ID == v.PluginApproval.ID {
					m.Plugins.Items[i].Profile.Approval = v.PluginApproval.Approval
				}
			}
		}
		if v.Plugins != nil {
			m.Plugins.Loading = false
			if v.Err != nil {
				m.Plugins.Error = v.Err.Error()
				if v.PluginApproval != nil {
					m.Plugins.Error = m.Theme.T("error.approvalRefresh") + v.Err.Error()
				}
			} else {
				m.Plugins.SetItems(*v.Plugins)
			}
			m.Plugins.Resize(m.Layout.Width, m.Layout.Height-2)
		}
		if v.InstalledPlugins != nil {
			m.InstalledPlugins.Loading = false
			if v.Err != nil {
				m.InstalledPlugins.Error = v.Err.Error()
			} else {
				m.InstalledPlugins.SetItems(*v.InstalledPlugins)
			}
			m.InstalledPlugins.Resize(m.Layout.Width, m.Layout.Height-2)
		}
		// m.Info is shared by several overlays: a result is written only
		// while its own panel is open, never over one opened since.
		if v.Published != "" && v.Err == nil {
			m.Status.Notice = m.Theme.Tf("notice.ceremonyPublished", v.Published)
		}
		if v.MemorySaved != nil && v.Err == nil {
			if v.MemorySaved.About == m.Header.About && v.MemorySaved.Events >= 0 {
				m.Header.Memories, m.Header.MemoriesKnown = v.MemorySaved.Events, true
			}
			m.Status.Notice = m.Theme.Tf("notice.memorySaved", v.MemorySaved.Events, v.MemorySaved.About, m.workspacePath(v.MemorySaved.Path))
			switch {
			case v.MemorySaved.Events == 1:
				m.Status.Notice = m.Theme.Tf("notice.memorySavedOne", v.MemorySaved.About, m.workspacePath(v.MemorySaved.Path))
			case v.MemorySaved.Events < 0:
				// kmp-mcp printed no count.
				m.Status.Notice = m.Theme.Tf("notice.memorySavedUncounted", v.MemorySaved.About, m.workspacePath(v.MemorySaved.Path))
			}
		}
		if v.MemoryForgotten != nil && v.Err == nil {
			m.Status.Notice = m.Theme.Tf("notice.memoryForgotten", v.MemoryForgotten.Ref, v.MemoryForgotten.Superseding)
		}
		if v.Tools != nil {
			var next tea.Cmd
			m, next = m.completeTools(*v.Tools, v.Err)
			followUp = tea.Batch(followUp, next)
		}
		if v.Skills != nil {
			m = m.completeSkills(*v.Skills, v.Err)
		}
		if v.Ceremonies != nil && v.CeremonyArm == nil && m.overlay == "ceremonies" {
			m.Info.SetContent(ceremoniesContent(*v.Ceremonies, v.Err, m.Theme))
			m.Info.Viewport.GotoTop()
		}
		if v.Ceremonies != nil && v.CeremonyArm != nil {
			m.Status.Notice = ""
			if v.Err != nil {
				m.Status.Error = v.Err.Error()
			} else {
				// Armed once this completion has settled the console.
				arm, listed := *v.CeremonyArm, *v.Ceremonies
				followUp = func() tea.Msg { return ceremonyArmMsg{arm: arm, listed: listed} }
			}
		}
		if v.MemoryCompared != nil && m.overlay == "memory" {
			content := memoryCompareContent(*v.MemoryCompared, m.Theme)
			if v.Err != nil {
				content = v.Err.Error()
			}
			m.Info.SetContent(content)
			m.Info.Viewport.GotoTop()
		}
		if v.OrchestratorPreparation != nil && m.overlay == "made-setup" {
			m.Info.SetContent(madePreparationContent(*v.OrchestratorPreparation, v.Err, m.Theme))
			m.Info.Viewport.GotoTop()
		}
		if v.EngineUpdates != nil && m.overlay == "updates" {
			m.Info.SetContent(m.failingEngines() + engineUpdateContent(*v.EngineUpdates, v.Err, m.Theme))
			m.Info.Viewport.GotoTop()
		}
		if v.Models != nil {
			if v.Err != nil {
				m.Models.SetError(v.Err)
			} else {
				m.Models.SetModels(*v.Models)
			}
		}
		if v.ModelSelection {
			if v.Err != nil {
				m.Models.SetError(v.Err)
			} else {
				m.overlay = ""
				m.Status.Notice = m.Theme.Tf("notice.modelSession", singleLine(string(m.Header.State.Model)))
				if v.DefaultSaved {
					m.Status.Notice = m.Theme.Tf("notice.modelDefault", singleLine(string(m.Header.State.Model)))
				}
			}
		}
		if v.Sessions != nil {
			m.Picker = NewSessionPicker(*v.Sessions, m.Header.State.Workspace)
			m.Picker.Held, m.Picker.Open = v.Held, m.Header.State.ID
			m.Picker.Tasks = planTaskSessions(m.PlanPanel.Records)
			m.Picker.NewRow = m.Header.State.Model != ""
			if m.deps.SessionLabels != nil {
				if labels, err := m.deps.SessionLabels.Load(m.lifetime.ctx); err == nil {
					m.Picker.Labels = labels
				}
			}
			m.overlay = "sessions"
		}
		switched := oldID != m.Header.State.ID
		if wasTurn {
			// The turn may have written files: the @ menu lists them again;
			// it may have titled the session.
			m.mention.stale = true
			m.loadTitleLabel()
		}
		if switched {
			// Commands allowed with S belong to the session they were
			// allowed in.
			m.allowed.reset()
			m.mention = mentionState{}
			m.overlay = ""
			m.SearchBox = SearchBox{}
			m.tokens = 0
			m.cached = 0
			m.turnCosts, m.turnLog = nil, nil
			m.loadTitleLabel()
			m = m.loadUsage()
			m.unsentPrompts = nil
			m.failures = nil
			m.resetPromptHistory()
			m.draft = ""
			m.draftOperationID = 0
			m.pendingPlanOutcomes = nil
			m = m.loadPlans().queueUnreportedPlans()
		}
		// returned says where a prompt the session did not take went; it
		// follows the operation's error, which cannot know.
		returned := ""
		if m.submittedPrompt != "" && v.Err != nil {
			messages := m.Header.State.Messages
			// StartTurn stores the prompt with console notes appended (a
			// resumed step, repair notices, the ceremony step), so the
			// stored message starts with the prompt rather than equals it.
			accepted := len(messages) > m.submittedAt && messages[m.submittedAt].Role == root.RoleUser && strings.HasPrefix(string(messages[m.submittedAt].Content), m.submittedPrompt)
			if !accepted {
				if m.Composer.Input.Value() == "" {
					m.Composer.Input.SetValue(m.submittedPrompt)
					returned = m.Theme.T("error.promptReturned")
				} else {
					m.unsentPrompts = append(m.unsentPrompts, m.submittedPrompt)
					returned = m.Theme.T("error.promptUnsent")
				}
			}
		}
		m.submittedPrompt = ""
		m.Status.State = v.Session.Status()
		if switched || v.Session.Status() != domain.StatusApproval {
			// A card keeps the turn's clock running; an end stops it.
			if elapsed := m.stopTurnClock(); elapsed > 0 && !switched {
				m.finishTurnUsage(len(v.Session.Export().Messages), elapsed)
				// A long turn rings at its end, unless the person stopped it.
				m.turnDone = elapsed >= notifyAfter && !errors.Is(v.Err, context.Canceled)
			}
		}
		if m.deps.ApprovalSettings != nil {
			m.Status.Autonomous = m.deps.ApprovalSettings.Autonomous()
		}
		state := v.Session.Export()
		if assistantInMessages(state.Messages, m.streamMessages) || (m.draftOperationID == v.ID && state.Draft == root.Text(m.draft)) {
			m.draft = ""
			m.draftOperationID = 0
		}
		steered := (m.steerCancelled == v.ID || m.closedCancelled == v.ID) && errors.Is(v.Err, context.Canceled)
		m.steerCancelled, m.closedCancelled = 0, 0
		m.cancelledAt = 0
		// The end of recording a failed turn's line keeps the turn's error
		// in the footer, saved or not.
		recorded := m.failureOperation == v.ID
		m.failureOperation = 0
		var failed *domain.TurnFailure
		if cancelled := errors.Is(v.Err, context.Canceled) && !steered && !recorded; cancelled && v.Err.Error() == context.Canceled.Error() && v.PluginApproval == nil {
			// On 10 October 2026 Esc left "! context canceled" across the
			// footer, hiding the state and the cost: the person's own Esc
			// is not an error, so it is said in the footer's state instead.
			m.Status.Error = ""
			m.Status.Notice = strings.TrimSpace(m.Theme.T("status.cancelled") + " " + returned)
			if m.exitCancelled == v.ID {
				m.Status.Notice = strings.TrimSpace(m.Theme.T("notice.exitCancelled") + " " + returned)
			}
			if m.queueReturned == v.ID {
				m.Status.Notice += " · " + m.Theme.T("notice.queueReturned")
			}
			if status := v.Session.Status(); wasTurn || status == domain.StatusStreaming || status == domain.StatusInterrupted || status == domain.StatusApproval {
				m.cancelledAt = len(m.Header.State.Messages) + 1
			}
		} else if v.Err != nil && !steered && !recorded {
			m.Status.Error = strings.Replace(m.Theme.ErrorText(v.Err), context.Canceled.Error(), m.Theme.T("status.cancelled"), 1)
			if v.PluginApproval != nil {
				m.Status.Error = m.Theme.T("error.approvalRefresh") + v.Err.Error()
			}
			if errors.Is(v.Err, domain.ErrToolCallLimit) {
				// The turn paused with its answer kept: say how it goes on,
				// in the person's language, and keep any error joined to it.
				m.Status.Error = strings.Replace(m.Status.Error, domain.ErrToolCallLimit.Error(), m.Theme.T("error.toolCallLimit"), 1)
			}
			m.Status.Error = m.budgetErrorText(v.Err, m.Status.Error)
			m.Status.Error = m.streamTimeoutText(v.Err, m.Status.Error)
			m.Status.Error = m.withProviderHint(v.Err, m.Status.Error)
			contextLimit := m.Theme.localContextLimitText(v.Err)
			if contextLimit != "" {
				m.Status.Error = contextLimit
			}
			if failure, ok := turnFailure(v.Err); ok && wasTurn && returned == "" {
				// The transcript keeps the failure once the footer moves on.
				if contextLimit != "" {
					failure = domain.TurnFailure{Message: contextLimit}
				}
				failed = &failure
			}
			if returned != "" {
				m.Status.Error += " " + returned
			}
		} else if m.draft == "" && !recorded {
			m.Status.Error = ""
		}
		m.exitCancelled, m.queueReturned = 0, 0
		if v.ID == m.restoreOperation {
			m.restoreOperation = 0
			if v.Err == nil {
				m.Status.Notice = m.restoredNotice(v.Session.Export())
				if v.UndoMemories != nil {
					m.Status.Notice += m.undoMemoriesNotice(*v.UndoMemories)
				}
			} else if changed := (application.FileChangedError{}); errors.As(v.Err, &changed) {
				m.Status.Error = m.Theme.Tf("changes.restoreChanged", singleLine(string(changed.Path)))
			} else if missing := (application.FileMissingError{}); errors.As(v.Err, &missing) {
				m.Status.Error = m.Theme.Tf("changes.restoreMissing", singleLine(string(missing.Path)))
			}
		}
		if v.Fresh && v.Err == nil {
			m.Status.Notice = m.Theme.T("notice.newStarted")
		}
		if v.ModelSelection && v.Err == nil && v.PreferenceErr != nil {
			m.Status.Error = m.Theme.T("error.modelDefault")
		}
		m.refreshTranscript()
		if switched {
			// Another session opens at its last message, not at the
			// offset the previous one was scrolled to.
			m.Transcript.Viewport.GotoBottom()
		}
		m.syncApproval()
		if stage := m.stageInstallCard(); stage != nil {
			followUp = tea.Batch(followUp, stage)
		}
		if m.steer.Peek() == "" && !m.inlineApproval() {
			m = m.autoOpenIncidentCard()
			m = m.autoOpenRepairPanel()
		}
		recount := followUp
		if wasTurn || switched {
			// The turn may have recorded memories: the header counts again.
			recount = tea.Batch(followUp, m.countMemories())
		}
		if failed != nil {
			if record := m.recordTurnFailure(*failed); record != nil {
				// A queued prompt starts when the line is recorded.
				return m, tea.Batch(record, recount)
			}
		}
		if record := m.recordPlanOutcomes(); record != nil {
			// A queued prompt starts when the outcome is recorded.
			return m, tea.Batch(record, recount)
		}
		if queued, ok := m.steer.Take(); ok {
			prompt := queued
			if v.Err != nil && !errors.Is(v.Err, context.Canceled) {
				// The queued turn starts now and clears the footer error
				// before it is drawn: the failure stays in the conversation.
				// A cancellation is the person's own Esc, not a failure.
				m.failures = append(m.failures, m.Status.Error)
			}
			m.refreshTranscript()
			m.record(application.DiagnosticEvent{Stage: application.DiagnosticInputSubmitted, OperationID: m.operationID + 1, Bytes: len(prompt), Messages: len(m.Header.State.Messages) + 1})
			m.submittedPrompt = string(prompt)
			m.submittedAt = len(m.Header.State.Messages)
			m.cost.beginTurn()
			m.startTurnClock()
			start := m.deps.Start
			store := m.deps.Store
			cmd := m.BeginOperation(func(ctx context.Context, s *domain.Session, emit func(application.Event) error) error {
				if len(s.Pending()) != 0 {
					next := *s
					if err := next.CancelPending(); err != nil {
						return err
					}
					if err := store.Save(ctx, next); err != nil {
						return err
					}
					*s = next
				}
				return start.Execute(ctx, s, prompt, emit)
			})
			m.markSending()
			return m, tea.Batch(cmd, recount)
		}
		return m, recount
	case ControlIntent:
		switch v {
		case "send":
			command := strings.TrimSpace(m.Composer.Input.Value())
			if suggestions := slashSuggestions(slashDraft(m.Composer.Input.Value())); len(suggestions) > 0 && m.overlay == "" {
				// Enter on a partial command runs the highlighted suggestion.
				command = suggestions[min(m.slashSelected, len(suggestions)-1)].name
			}
			command, args, known := parseSlash(command)
			if known {
				m.rememberCommand(strings.TrimSpace(command + " " + args))
			}
			if known && args != "" {
				return m.slashWithText(command, args)
			}
			if command == "/exit" {
				if m.Busy {
					// The first /exit stops the work; on 12 October 2026 it
					// stayed in the composer and the next Enter quit.
					m.Composer.Input.Reset()
					m.exitCancelled = m.operationID
					m.Status.Notice = m.Theme.T("notice.exitCancelled")
					return m.Update(ControlIntent("cancel"))
				}
				return m.quit()
			}
			if word, unknown := unknownSlashWord(command, string(m.Header.State.Workspace)); unknown {
				// The draft stays in the composer to be corrected.
				m.Status.Error = m.Theme.Tf("error.unknownCommand", word)
				return m, nil
			}
			if !known {
				// Text that only starts with "/" (a path) is a prompt.
				return m.submitDraft()
			}
			if command == "/new" {
				changed, cmd := m.newSession()
				if cmd != nil {
					changed.Composer.Input.Reset()
				}
				return changed, cmd
			}
			if command == "/update" {
				changed, cmd := m.updateEngines()
				if cmd != nil {
					changed.Composer.Input.Reset()
				}
				return changed, cmd
			}
			if command == "/approvals" {
				m.Composer.Input.Reset()
				return m.Update(ControlIntent("approvals"))
			}
			if command == "/undo" {
				return m.askUndo()
			}
			if command == "/copy" {
				m.Composer.Input.Reset()
				return m, m.copyLatest()
			}
			if command == "/clean-screen" {
				return m.cleanScreen(), nil
			}
			if command == "/natural-writing" {
				return m.toggleNaturalWriting()
			}
			if command == "/axlr-info" {
				return m.openAxlrInfo(false)
			}
			if command == "/help" {
				// On 20 October 2026 /help was "Unknown command" while the
				// footer offered f1 help.
				m.Composer.Input.Reset()
				return m.Update(ControlIntent("help"))
			}
			if command == "/export" {
				return m.exportSession("")
			}
			if command == "/usage" {
				m.Composer.Input.Reset()
				return m.openUsagePanel(), nil
			}
			if command == "/session" {
				m.Composer.Input.Reset()
				return m.openSessionPanel(), nil
			}
			if command == "/jobs" {
				m.Composer.Input.Reset()
				return m.openJobsPanel(), nil
			}
			if command == "/stop-ceremony" {
				m.Composer.Input.Reset()
				return m.stopCeremony()
			}
			if command == "/ceremony" {
				return m.ceremonyCommand("")
			}
			if command == "/memory" {
				return m.memoryCommand("")
			}
			if command == "/tools" {
				return m.toolsCommand("")
			}
			if command == "/skills" {
				return m.skillsCommand("")
			}
			if command == "/changes" || command == "/diff" {
				m.Composer.Input.Reset()
				return m.Update(ControlIntent("changes"))
			}
			if command == "/incident" || command == "/repair" || command == "/improve" || command == "/plan" {
				if _, awaiting := m.incidentRun(); awaiting {
					m.Composer.Input.Reset()
					return m.openIncidentCard(), nil
				}
			}
			if command == "/plan" && m.deps.Plans != nil {
				// The plans are shown first, the running or interrupted
				// ones and the recent ones with their outcome; n in the
				// panel arms plan mode for a new brief. On 10 October 2026
				// /plan with no plan running set plan mode silently, and the
				// next prompt, a question, became a brief.
				m.Composer.Input.Reset()
				return m.openPlanPanel(), nil
			}
			if command == "/plan" {
				return m.armPlanMode()
			}
			if command == "/repair" && len(m.repairRecords()) > 0 || command == "/improve" && improvementRecords(m.repairRecords()) {
				// Repairs and improvements the agent requested from this
				// session, or that wait for the person, are shown before any
				// mode change; n in the panel then selects the mode.
				m.Composer.Input.Reset()
				m = m.openRepairPanel()
				m.RepairPanel.mode = slashModes[command]
				return m, nil
			}
			if mode, ok := slashModes[command]; ok {
				return m.switchMode(mode)
			}
			if command == "/autonomy on" || command == "/autonomy off" || command == "/autonomy" {
				settings := m.deps.ApprovalSettings
				if settings == nil {
					m.Status.Error = m.Theme.T("error.approvalSettings")
					return m, nil
				}
				if command != "/autonomy" {
					if err := settings.SetAutonomous(m.lifetime.ctx, command == "/autonomy on"); err != nil {
						m.Status.Error = m.Theme.ErrorText(err)
						return m, nil
					}
				}
				m.Status.Autonomous = settings.Autonomous()
				m.Status.Error = ""
				if command == "/autonomy" {
					// Bare /autonomy changes nothing: it says which way it is set.
					m.Status.Notice = m.Theme.T("notice.autonomyOff")
					if m.Status.Autonomous {
						m.Status.Notice = m.Theme.T("notice.autonomyOn")
					}
				}
				m.Composer.Input.Reset()
				return m, nil
			}
			if command == "/theme" {
				m.Composer.Input.Reset()
				next, cmd, _ := m.navigation(ControlIntent("theme"))
				return next, cmd
			}
			if command == "/mcp" || command == "/plugin" {
				intent := ControlIntent("mcp")
				if command == "/plugin" {
					intent = "plugins"
				}
				next, cmd, _ := m.navigation(intent)
				changed := next.(AppModel)
				if cmd != nil {
					changed.Composer.Input.Reset()
				}
				return changed, cmd
			}
			if command == "/model" {
				next, cmd, _ := m.navigation(ControlIntent("models"))
				changed := next.(AppModel)
				if cmd != nil {
					changed.Composer.Input.Reset()
				}
				return changed, cmd
			}
			return m.submitDraft()
		case "cancel":
			if m.cancel != nil {
				m.cancel()
			}
			return m, nil
		}
	case tea.KeyPressMsg:
		m.Status.Notice = ""
		if v.String() != "ctrl+c" {
			// Any other key disarms a first Ctrl+C.
			m.quitArmedAt = time.Time{}
		}
		if m.mentionActive() {
			if next, cmd, handled := m.mentionKeyPress(v); handled {
				return next, cmd
			}
		}
		if suggestions := slashSuggestions(slashDraft(m.Composer.Input.Value())); len(suggestions) > 0 && m.overlay == "" {
			switch v.String() {
			case "up":
				m.slashSelected = max(0, min(m.slashSelected, len(suggestions)-1)-1)
				m.slashTop = slashWindow(m.slashTop, m.slashSelected, len(suggestions), m.slashLimit())
				return m, nil
			case "down":
				m.slashSelected = min(len(suggestions)-1, m.slashSelected+1)
				m.slashTop = slashWindow(m.slashTop, m.slashSelected, len(suggestions), m.slashLimit())
				return m, nil
			case "tab":
				name := suggestions[min(m.slashSelected, len(suggestions)-1)].name
				if word, _, _ := strings.Cut(name, " "); slashUsage(word) != word {
					// A command that takes text is completed ready for it.
					name += " "
				}
				m.Composer.Input.SetValue(name)
				m.Composer.Input.CursorEnd()
				m.slashSelected = 0
				return m, nil
			}
		}
		switch v.String() {
		case "up":
			// Like a shell, Up changes entry only from the first line, so a
			// recalled multi-line prompt can be walked up line by line.
			if m.overlay == "" && m.Composer.Input.Line() == 0 && m.previousPrompt() {
				return m, nil
			}
		case "down":
			if m.overlay == "" && m.historyIndex < len(m.promptHistory) && m.Composer.Input.Line() >= m.Composer.Input.LineCount()-1 && m.nextPrompt() {
				return m, nil
			}
		case "enter":
			return m.Update(m.Composer.Intent(v))
		case "ctrl+g":
			if m.overlay == "" {
				return m.editDraft()
			}
		case "esc":
			if m.Transcript.Selection.Set {
				m.clearSelection()
				return m, nil
			}
			return m.Update(ControlIntent("cancel"))
		case "ctrl+c":
			if m.Busy {
				return m.Update(ControlIntent("cancel"))
			}
			return m.quitKey()
		case "pgup":
			m.Transcript.Viewport.PageUp()
			return m, nil
		case "pgdown":
			m.Transcript.Viewport.PageDown()
			m.markBottom()
			return m, nil
		case "ctrl+end":
			m.jumpBottom()
			return m, nil
		case "ctrl+home":
			m.Transcript.Viewport.GotoTop()
			return m, nil
		case "end":
			if m.overlay == "" && m.Composer.Input.Value() == "" {
				// End belongs to the composer while it holds a draft.
				m.jumpBottom()
				return m, nil
			}
		}
	case tea.MouseClickMsg:
		if v.Button == tea.MouseLeft {
			for _, id := range []string{"send", "cancel"} {
				if m.zones.Get(m.prefix + id).InBounds(v) {
					return m.Update(ControlIntent(id))
				}
			}
			if _, away := m.newLines(); away && m.zones.Get(m.prefix+"jump-bottom").InBounds(v) {
				m.jumpBottom()
				return m, nil
			}
			if m.mentionActive() {
				for i, path := range m.mentionMatches() {
					if m.zones.Get(fmt.Sprintf("%smention-%d", m.prefix, i)).InBounds(v) {
						m.insertMention(path)
						return m, nil
					}
				}
			}
			suggestions := slashSuggestions(slashDraft(m.Composer.Input.Value()))
			for i := range suggestions {
				if m.zones.Get(fmt.Sprintf("%sslash-%d", m.prefix, i)).InBounds(v) {
					m.slashSelected = i
					return m.Update(ControlIntent("send"))
				}
			}
			// A press on the conversation starts a selection that the
			// release copies; the terminal keeps Shift+drag for itself.
			m.beginSelection(v)
		}
		return m, nil
	case naturalTick:
		return m.typeNext(v.gen)
	case tea.PasteMsg:
		if m.UIPreferences.NaturalWriting && !m.inlineApproval() {
			next, cmd, typed := m.typePaste(v.Content)
			if typed {
				return next, cmd
			}
			m = next
		}
		// A long paste is a token in the composer; the prompt sent carries
		// it whole.
		m.paste(v.Content)
		m.slashSelected = 0
		m.resizeComposer()
		return m, nil
	case tea.MouseMotionMsg:
		m.extendSelection(v)
		return m, nil
	case tea.MouseReleaseMsg:
		return m, m.endSelection(v)
	case tea.MouseWheelMsg:
		var cmd tea.Cmd
		m.Transcript.Viewport, cmd = m.Transcript.Viewport.Update(v)
		m.markBottom()
		return m, cmd
	}
	var cmd tea.Cmd
	before := m.Composer.Input.Value()
	m.Composer, cmd = m.Composer.Update(msg)
	if m.Composer.Input.Value() != before {
		if _, typed := msg.(tea.KeyPressMsg); typed {
			m.typedAt = time.Now()
		}
		m.slashSelected = 0
		m.mention.selected, m.mention.top = 0, 0
	}
	m.resizeComposer()
	if m.mentionActive() {
		if load := m.loadFiles(false); load != nil {
			cmd = tea.Batch(cmd, load)
		}
	}
	return m, cmd
}
func (m AppModel) View() tea.View {
	_, span := application.StartDiagnosticSpan(m.deps.Context, m.deps.Diagnostics, application.DiagnosticActionRender, application.DiagnosticEvent{OperationID: m.operationID, Width: max(0, m.Layout.Width), Height: max(0, m.Layout.Height)})
	defer span.End(application.DiagnosticErrorNone)
	var started time.Time
	if m.deps.Diagnostics != nil {
		started = time.Now()
	}
	var content string
	if m.Layout.TooSmall || m.Layout.Width == 0 {
		content = ansi.Truncate(m.Theme.T("app.resize"), max(1, m.Layout.Width), "")
	} else {
		composer, footer := m.Composer.View(m.Layout.Width), m.footerView()
		if m.inlineApproval() {
			composer = m.approvalCard()
		} else if m.overlay == "search" {
			composer, footer = m.searchArea(), m.searchFooter()
		}
		body := m.mainTranscript()
		var menu []string
		if suggestions := slashSuggestions(slashDraft(m.Composer.Input.Value())); len(suggestions) > 0 && m.overlay == "" && !m.inlineApproval() {
			menu = m.slashMenu(suggestions)
		} else if m.mentionActive() {
			menu = m.mentionMenu()
		} else if m.overlay == "" {
			menu = m.scrollPill()
		}
		if len(menu) > 0 {
			lines := strings.Split(body, "\n")
			menu = menu[max(0, len(menu)-len(lines)):]
			body = strings.Join(append(lines[:len(lines)-len(menu)], menu...), "\n")
		}
		content = lipgloss.JoinVertical(lipgloss.Left, m.headerNow().View(m.Layout.Width, m.Theme), body, composer, footer)
	}
	if !m.Layout.TooSmall && m.Layout.Width > 0 {
		content = m.overlayView(content)
	}
	content = m.zones.Scan(content)
	if m.Theme.Monochrome {
		content = ansi.Strip(content)
	}
	view := tea.NewView(content)
	if !m.Theme.Monochrome && m.Theme.ID != "" && m.Theme.ID != domain.ThemeAuto {
		p := m.Theme.palette()
		view.BackgroundColor = lipgloss.Color(p.Background)
		view.ForegroundColor = lipgloss.Color(p.Text)
	}
	if !m.Layout.TooSmall && m.Layout.Width > 0 && !m.approvalFocus() && m.overlay == "" {
		view.Cursor = m.Composer.Input.Cursor()
		if view.Cursor != nil {
			// Header, the conversation as drawn (a long error takes rows
			// from it) and the rule above the composer.
			view.Cursor.Y += 2 + m.Layout.BodyHeight - (m.footerRows() - 1)
		}
	}
	if !m.Layout.TooSmall && m.Layout.Width > 0 && m.overlay == "models" && !m.approvalFocus() {
		view.Cursor = m.Models.Input.Cursor()
		if view.Cursor != nil {
			view.Cursor.Y++
		}
	}
	if !m.Layout.TooSmall && m.overlay == "palette" && m.Palette.List.SettingFilter() && !m.approvalFocus() {
		view.Cursor = m.Palette.List.FilterInput.Cursor()
		if view.Cursor != nil {
			view.Cursor.X += 2
			view.Cursor.Y += 4
		}
	}
	if !m.Layout.TooSmall && m.overlay == "mcp" && (m.Plugins.searching || m.Plugins.installing) {
		if m.Plugins.installing {
			view.Cursor = m.Plugins.InstallInput.Cursor()
		} else {
			view.Cursor = m.Plugins.Search.Cursor()
		}
		if view.Cursor != nil {
			if m.Plugins.installing {
				view.Cursor.Y += 4
			} else {
				view.Cursor.Y++
			}
		}
	}
	if !m.Layout.TooSmall && m.overlay == "plugins" && (m.InstalledPlugins.searching || m.InstalledPlugins.addingMarketplace) {
		if m.InstalledPlugins.addingMarketplace {
			view.Cursor = m.InstalledPlugins.MarketplaceInput.Cursor()
		} else {
			view.Cursor = m.InstalledPlugins.Search.Cursor()
		}
		if view.Cursor != nil {
			if m.InstalledPlugins.addingMarketplace {
				view.Cursor.Y += 4
			} else {
				view.Cursor.Y++
			}
		}
	}
	if !m.Layout.TooSmall && m.overlay == "search" && !m.approvalFocus() {
		view.Cursor = m.SearchBox.Input.Cursor()
		if view.Cursor != nil {
			// Header, conversation and the rule above the search row.
			view.Cursor.Y += 2 + m.Layout.BodyHeight
		}
	}
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	if m.titleReady && !m.quitting {
		// The renderer writes the title in order with the frames; on 12
		// October 2026 titles sent as separate writes from batched commands
		// arrived out of order and left "working" on an idle console.
		view.WindowTitle = m.windowTitle()
	}
	if m.deps.Diagnostics != nil {
		m.record(application.DiagnosticEvent{Stage: application.DiagnosticRender, Width: lipgloss.Width(content), Height: lipgloss.Height(content), ElapsedMilliseconds: time.Since(started).Milliseconds()})
	}
	return view
}

// Failed submissions remain display state, never valid model history.
func (m *AppModel) refreshTranscript() {
	if !m.Transcript.Selection.Active {
		// New rows move the lines a finished selection pointed at.
		m.clearSelection()
	}
	m.markBottom()
	defer m.markBottom()
	m.syncChangeImport()
	m.Changes.SetSession(m.Header.State)
	m.Transcript.Pastes = m.pasted
	m.Transcript.TurnCosts = m.turnCostLines()
	m.Transcript.Executing = ""
	if m.toolExecuting {
		m.Transcript.Executing = m.executingCall
	}
	m.Transcript.SetSession(m.Header.State, m.draft, m.Theme)
	if len(m.unsentPrompts) > 0 {
		m.Transcript.AppendUnsent(m.unsentPrompts)
	}
	m.Transcript.AppendFailures(m.failures)
	if m.cancelledAt == len(m.Header.State.Messages)+1 && !m.Busy {
		m.Transcript.AppendCancelled()
	}
	if m.Busy && m.streamPending && m.reasoningTail != "" {
		m.Transcript.AppendThinking(m.reasoningTail)
	}
	m.Transcript.AppendQueued(m.steer.Peek())
	m.refreshSearch()
}

// submitDraft sends the composer's text as a prompt: queued into the
// running turn, refused with a reason, or starting a new turn.
func (m AppModel) submitDraft() (tea.Model, tea.Cmd) {
	if m.Busy && strings.TrimSpace(m.Composer.Input.Value()) != "" && m.turnRunning() {
		message := m.expandPastes(m.Composer.Input.Value())
		m.pastes = nil
		m.rememberPrompt(message)
		m.steer.Add(message)
		m.record(application.DiagnosticEvent{Stage: application.DiagnosticPromptQueued, Bytes: len(message)})
		m.Composer.Input.Reset()
		m.clearStaleError()
		m.refreshTranscript()
		// A person who sends goes to what they sent: on 14 October 2026 a
		// prompt sent while scrolled up left it, its tool rows and its
		// approval card below the view behind "↓ 34 new lines · End".
		m.jumpBottom()
		// The queued message waits for the current model step: the turn
		// takes it after its next tool step, or it starts the next turn.
		return m, nil
	}
	if strings.TrimSpace(m.Composer.Input.Value()) == "" {
		return m, nil
	}
	if m.Busy {
		// An operation that is not a turn runs (an update, MADE
		// preparation, a list): the draft stays, and the person
		// learns why it was not sent.
		m.Status.Notice = m.Theme.T("notice.operationRunning")
		return m, nil
	}
	if m.Header.State.ID == "" {
		m.Status.Error = m.Theme.T("error.noModel")
		return m, nil
	}
	if m.Header.State.Status != domain.StatusIdle && m.Header.State.Status != domain.StatusComplete && m.Header.State.Status != domain.StatusInterrupted {
		m.Status.Error = m.Theme.T("error.turnActive")
		return m, nil
	}
	if m.deps.Session == nil || len(m.deps.Session.Pending()) != 0 {
		m.Status.Error = m.Theme.T("error.promptPending")
		return m, nil
	}
	prompt := root.Text(m.expandPastes(m.Composer.Input.Value()))
	m.pastes = nil
	m.rememberPrompt(string(prompt))
	m.record(application.DiagnosticEvent{Stage: application.DiagnosticInputSubmitted, OperationID: m.operationID + 1, Bytes: len(prompt), Messages: len(m.Header.State.Messages) + 1})
	m.submittedPrompt = string(prompt)
	m.submittedAt = len(m.Header.State.Messages)
	m.cost.beginTurn()
	m.startTurnClock()
	m.Composer.Input.Reset()
	m.Status.Error = ""
	if m.deps.LaunchSettingsChanged != nil {
		// An edit of a launch-only key in another editor applies after a
		// restart: the person learns it at each prompt until then.
		if changed := m.deps.LaunchSettingsChanged(m.deps.Context); len(changed) > 0 {
			m.Status.Notice = m.Theme.Tf("notice.settingsChanged", strings.Join(changed, ", "))
		}
	}
	m.failures = nil
	m.draft = ""
	m.draftOperationID = 0
	if m.Header.State.Status == domain.StatusInterrupted && m.Header.State.Draft != "" {
		m.Header.State.ArchivedDrafts = append(m.Header.State.ArchivedDrafts, domain.ArchivedDraft{AfterMessage: len(m.Header.State.Messages), Content: m.Header.State.Draft})
		m.Header.State.Draft = ""
	}
	m.Header.State.Messages = append(m.Header.State.Messages, root.Message{Role: root.RoleUser, Content: prompt})
	m.refreshTranscript()
	m.jumpBottom()
	cmd := m.BeginOperation(func(ctx context.Context, s *domain.Session, emit func(application.Event) error) error {
		return m.deps.Start.Execute(ctx, s, prompt, emit)
	})
	m.markSending()
	return m, cmd
}

// slashWithText runs a known command typed with text after it. /model
// opens the picker filtered by the text, a work mode is selected and the
// text sent as the prompt, and any other command shows how it is written:
// nothing is sent to the model.
func (m AppModel) slashWithText(command, text string) (tea.Model, tea.Cmd) {
	switch {
	case command == "/model":
		next, cmd, _ := m.navigation(ControlIntent("models"))
		changed := next.(AppModel)
		if cmd != nil {
			changed.Composer.Input.Reset()
			changed.Models.Input.SetValue(text)
		}
		return changed, cmd
	case command == "/export":
		return m.exportSession(text)
	case command == "/ceremony":
		return m.ceremonyCommand(text)
	case command == "/memory":
		return m.memoryCommand(text)
	case command == "/tools":
		return m.toolsCommand(text)
	case command == "/skills":
		return m.skillsCommand(text)
	case command == "/session":
		fields := strings.Fields(text)
		if strings.EqualFold(fields[0], "export") {
			return m.exportSessionBundle(strings.Join(fields[1:], " "))
		}
		m.Status.Notice = m.Theme.Tf("notice.slashUsage", slashUsage("/session"))
		return m, nil
	case command == "/copy" && (strings.EqualFold(text, "code") || strings.Trim(text, "0123456789") == ""):
		m.Composer.Input.Reset()
		return m, m.copyCode(strings.ToLower(text))
	case command == "/plan":
		return m.planWithGoal(text)
	case slashPromptModes[command]:
		changed, cmd := m.switchMode(slashModes[command])
		if changed.Status.Error != "" {
			// Refused (busy, a call pending): the draft stays as typed.
			return changed, cmd
		}
		changed.Composer.Input.SetValue(text)
		return changed.submitDraft()
	}
	m.Status.Error = ""
	m.Status.Notice = m.Theme.Tf("notice.slashUsage", slashUsage(command))
	return m, nil
}
