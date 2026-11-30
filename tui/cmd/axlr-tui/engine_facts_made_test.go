package main

import (
	"strings"
	"testing"

	"github.com/underpass-ai/AXLR/tui/application"
)

// Issue #278: without a work identity /mcp names no grant (it showed the
// digest of an empty identity) and says why there is none.
func TestMADEFactsWithoutAWorkIdentityNameNoGrant(t *testing.T) {
	facts := engineFacts(kmpStore{}, false, application.HostIdentity{}, true)["made"]
	if len(facts) != 1 || facts[0].Key != "mcp.identity" || facts[0].ValueKey != "mcp.identityNone" {
		t.Fatalf("facts %+v", facts)
	}
	facts = engineFacts(kmpStore{}, false, application.HostIdentity{Owner: "axlr-work-1"}, true)["made"]
	if len(facts) != 2 || facts[1].Key != "mcp.grant" || !strings.HasPrefix(facts[1].Value, "axlr-default-work-v3-") {
		t.Fatalf("facts %+v", facts)
	}
}
