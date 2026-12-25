package compose

import (
	"path/filepath"

	root "github.com/underpass-ai/AXLR/domain"

	"github.com/underpass-ai/AXLR/tui/adapters/catalog"
	"github.com/underpass-ai/AXLR/tui/adapters/ceremonyhost"
	"github.com/underpass-ai/AXLR/tui/adapters/localmodels"
	"github.com/underpass-ai/AXLR/tui/adapters/registry"
	"github.com/underpass-ai/AXLR/tui/adapters/storage"
	"github.com/underpass-ai/AXLR/tui/adapters/tokens"
	"github.com/underpass-ai/AXLR/tui/application"
)

// Equipment is what a continuation's own tools need beyond the model loop.
type Equipment struct {
	Settings storage.UserSettings
	// State is AXLR's private state directory: <XDG_STATE_HOME>/axlr for
	// the console, state_dir for the service. Forged tools, catalogs and
	// the registry key live under it.
	State string
	Store application.SessionStorePort
	// Usage keeps each session's ledger beside its snapshot, Receipts its
	// receipt journal; nil Receipts keeps no receipt.
	Usage    application.SessionUsagePort
	Receipts application.SessionReceiptPort
	// Labels and About bind a successor to its predecessor's title and to
	// the checkout's memory about; nil Labels binds nothing.
	Labels  application.SessionLabelsPort
	About   string
	Windows localmodels.Windows
	Tools   application.ToolExecutionPort
	// Memory is true with KMP connected: axlr_remember and axlr_recall.
	Memory bool
	// InstallOnly keeps the model from forging tools; a catalog's signed
	// tools still install.
	InstallOnly bool
	// Routing is what the console knows of an execution's candidate
	// models (model_routing.go); nil refuses the requests of a session
	// with a routing.
	Routing application.ModelRoutingPort
	// Note says what could not be equipped; nil says nothing.
	Note func(string)
}

// Equip gives a continuation the usage ledger and cost cap, the receipt
// journal, the model router with each model's stats under the state,
// axlr_deliver, the context cap
// with its successor sessions (decision D10), forged and catalog tools when
// settings enable them, and the memory tools with KMP. The catalog use case
// it returns serves the console's /tools; it is the zero value with forged
// tools off.
func Equip(c *application.ContinueTurnUseCase, e Equipment) (application.CatalogUseCase, error) {
	c.Usage, c.MaxSessionUSD, c.Receipts = e.Usage, e.Settings.MaxSessionUSD, e.Receipts
	c.TurnToolCalls = e.Settings.TurnToolCalls
	// What each model's requests said, across sessions and launches,
	// ranks an execution's candidates.
	stats, err := storage.NewModelStatsStore(filepath.Join(e.State, "model-stats.json"))
	if err != nil {
		return application.CatalogUseCase{}, err
	}
	c.ModelStats, c.Routing = stats, e.Routing
	// axlr_deliver hands the execution's deliverables over in the workspace.
	c.Deliverables = storage.Deliverables{}
	// Local endpoints compact in place. Remote requests open a successor
	// past the cap so their retained prompt prefix remains cacheable.
	if counter, err := tokens.New(); err != nil {
		if e.Note != nil {
			e.Note("token counter unavailable, the byte budgets apply: " + err.Error())
		}
	} else {
		scale := &application.TokenScale{}
		if memory, ok := c.Calibration.(application.TokenScaleMemory); ok {
			// The factor measured in earlier launches sizes the first request.
			scale.Memory = memory
		}
		c.Tokens, c.ContextCap, c.Scale = counter, e.Windows.ContextCap, scale
		// A local model's request sends its last cut unchanged until the
		// next one, so its server keeps its prefix cache.
		c.Cuts = &application.LocalContextCuts{}
		c.LocalModel = func(model root.ModelID) bool { _, local := e.Windows.Local[model]; return local }
		c.Successor = Successors{Create: application.CreateSessionUseCase{Store: e.Store, Labels: e.Labels, About: e.About}, Labels: e.Labels, Store: e.Store, Usage: e.Usage}
	}
	var tools application.CatalogUseCase
	if e.Settings.ForgedToolsEnabled() {
		// The model forges workspace tools and runs them in the same session.
		forged, err := storage.NewForgedToolStore(filepath.Join(e.State, "forged-tools"))
		if err != nil {
			return application.CatalogUseCase{}, err
		}
		var registered application.ForgedToolsPort = forged
		if e.InstallOnly {
			registered = application.InstallOnlyTools{ForgedToolsPort: forged}
		}
		c.Forge = registered
		// The catalogs of pre-forged tools: axlr_catalog, axlr_install_tool
		// and /tools read their signed indexes, cached under the state.
		client := &catalog.Client{Dir: filepath.Join(e.State, "catalog"), Entries: e.Settings.EffectiveCatalogs()}
		c.Catalog = client
		// The registry's client identity: one key under the state, signed
		// requests for /tools enroll and /tools publish.
		tools = application.CatalogUseCase{Catalog: client, Forge: registered, Keys: &registry.KeyStore{Dir: filepath.Join(e.State, "registry")}, Registry: &registry.Client{}, Files: forged}
		// axlr_publish_tool takes the steps /tools publish takes, on a card.
		c.Publisher = tools
	}
	if e.Memory {
		// axlr_remember writes the model's memories in one call;
		// axlr_recall reads them in one.
		c.Remember = ceremonyhost.Memory{Tools: e.Tools}
		c.Recall = ceremonyhost.Memory{Tools: e.Tools}
	}
	return tools, nil
}
