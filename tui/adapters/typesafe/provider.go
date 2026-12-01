package typesafe

import (
	"fmt"
	"strings"
)

// The providers that reach Jev, by the name jev.provider gives them.
const (
	// ProviderOpenRouter reaches Jev through OpenRouter, which routes a bare
	// id such as jev-1.14 to typesafe/jev-1.14. It is the default.
	ProviderOpenRouter = "openrouter"
	// ProviderTypeSafe reaches Jev at TypeSafe's own API.
	ProviderTypeSafe = "typesafe"
)

// Provider is one route to Jev: where the request goes, the variable that
// holds its key, the model asked when settings name none, and the name the
// console shows. Never a -latest alias for a default.
type Provider struct {
	Name         string
	Display      string
	Endpoint     string
	KeyVariable  string
	DefaultModel string
}

// OpenRouter serves Jev under ids without the snapshot's patch number:
// typesafe/jev-1.14 exists, typesafe/jev-1.14.0 does not.
var OpenRouter = Provider{
	Name:         ProviderOpenRouter,
	Display:      "OpenRouter",
	Endpoint:     "https://openrouter.ai/api/v1/systemone",
	KeyVariable:  "OPENROUTER_API_KEY",
	DefaultModel: "jev-1.14",
}

// TypeSafe is Jev's own API, which names versions in full.
var TypeSafe = Provider{
	Name:         ProviderTypeSafe,
	Display:      "TypeSafe",
	Endpoint:     "https://api.typesafe.ai/v1/systemone",
	KeyVariable:  "TYPESAFE_API_KEY",
	DefaultModel: "jev-1.14.0",
}

// LookupProvider is the provider jev.provider names; empty is OpenRouter.
func LookupProvider(name string) (Provider, error) {
	switch name {
	case "", ProviderOpenRouter:
		return OpenRouter, nil
	case ProviderTypeSafe:
		return TypeSafe, nil
	}
	return Provider{}, fmt.Errorf("jev.provider must be openrouter or typesafe, not %q", name)
}

// answeredBy reports whether the model an answer names is the one asked.
// TypeSafe names the model as asked. OpenRouter names its own id of the
// snapshot that served: the id as asked, typesafe/ and the id, or
// typesafe/, the id, "-" and an eight-digit date (typesafe/jev-1.13-20260917
// for jev-1.13). Nothing else passes.
func (p Provider) answeredBy(answered, asked string) bool {
	if answered == asked {
		return true
	}
	if p.Name != ProviderOpenRouter {
		return false
	}
	rest, ok := strings.CutPrefix(answered, "typesafe/"+asked)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	date, ok := strings.CutPrefix(rest, "-")
	if !ok || len(date) != 8 {
		return false
	}
	for _, digit := range date {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}
