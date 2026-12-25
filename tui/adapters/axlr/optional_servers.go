package axlr

import (
	"context"
	"errors"
	"sync"
	"time"

	root "github.com/underpass-ai/AXLR/domain"
	"github.com/underpass-ai/AXLR/tui/domain"
)

const (
	// optionalDiscovery bounds one discovery of an optional server: the
	// turn that asks waits for it, and the manager serves one operation at
	// a time.
	optionalDiscovery = 5 * time.Second
	// optionalRetry is how long a server that failed is left alone, so a
	// dead one does not cost every turn its timeout.
	optionalRetry = 30 * time.Second
)

// OptionalServers are the MCP servers a turn can do without: one that fails
// its discovery leaves its tools out of the turn instead of ending it.
type OptionalServers struct {
	ids map[root.PluginID]bool
	log func(string)
	now func() time.Time
	mu  sync.Mutex
	// failed is when each server last failed.
	failed map[root.PluginID]time.Time
}

// NewOptionalServers makes ids optional; log, when not nil, hears each
// failure once per attempt.
func NewOptionalServers(ids []root.PluginID, log func(string)) *OptionalServers {
	optional := &OptionalServers{ids: map[root.PluginID]bool{}, log: log, now: time.Now, failed: map[root.PluginID]time.Time{}}
	for _, id := range ids {
		optional.ids[id] = true
	}
	return optional
}

func (o *OptionalServers) has(id root.PluginID) bool { return o != nil && o.ids[id] }

// discover asks an optional server for its tools; none when it fails, or
// failed a moment ago. Only ctx's own end is an error.
func (o *OptionalServers) discover(ctx context.Context, id root.PluginID, list func(context.Context, root.PluginID) ([]root.PluginTool, error)) ([]root.PluginTool, error) {
	o.mu.Lock()
	at, failed := o.failed[id]
	resting := failed && o.now().Sub(at) < optionalRetry
	o.mu.Unlock()
	if resting {
		return nil, nil
	}
	bounded, cancel := context.WithTimeout(ctx, optionalDiscovery)
	defer cancel()
	tools, err := list(bounded, id)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	kept := make([]root.PluginTool, 0, len(tools))
	for _, tool := range tools {
		// One tool the model could not be offered would otherwise end the
		// turn for the engines' tools too.
		if _, schema := root.NewJSONObject(tool.InputSchema.Bytes()); schema != nil {
			err = errors.Join(err, errors.New("a tool's schema is not an object"))
			continue
		}
		if _, text := root.NewText(tool.Description); text != nil {
			err = errors.Join(err, errors.New("a tool's description is not valid text"))
			continue
		}
		if _, name := domain.NewPluginToolIdentity(tool.Ref); name != nil {
			err = errors.Join(err, errors.New("a tool's name is not valid"))
			continue
		}
		kept = append(kept, tool)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err != nil && len(kept) == 0 {
		o.failed[id] = o.now()
	} else {
		delete(o.failed, id)
	}
	if err != nil && o.log != nil {
		// The error may carry the server's own text or its address.
		o.log("MCP server " + id.String() + ": discovery failed; its missing tools are left out of the turn")
	}
	return kept, nil
}
