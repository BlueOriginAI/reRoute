package gateway

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/remocode/reroute/internal/catalog"
	"github.com/remocode/reroute/internal/provider"
)

// A Remote reroute searches the web for the models it serves as it would
// for its own agents: by the model's provider, when that searches by
// itself, else with its own searcher. Its list says which of the two for
// each model (web_search: "native" or "reroute"), and a web search offered
// to one of them goes to it as it was offered rather than being run here
// with this reroute's searcher (Player on Discord: remoteReroute/glm-5.3's
// searches went to another model). Only a model it searches by itself,
// natively, is one this reroute may search with for its other models: a
// search reroute runs for another model is marked (SearchingHeader), and
// the other reroute runs no searcher of its own for it, so two reroutes
// that each name the other never ask each other in turn.

// SearchingHeader marks a request a reroute made to search for another
// model, to a remote reroute, which then searches only by the model itself.
const SearchingHeader = "X-Reroute-Searching"

// Web search as a Remote reroute's list says it.
const (
	searchNative  = "native"
	searchReroute = "reroute"
)

// remoteSearch is how a Remote reroute says it searches the web for model,
// "" for another provider or a model it doesn't.
func remoteSearch(p provider.Provider, model string) string {
	if !p.IsRemoteReroute() {
		return ""
	}
	if i := slices.IndexFunc(p.Available(), func(m catalog.Model) bool { return m.ID == model }); i >= 0 {
		return p.Available()[i].WebSearch
	}
	return ""
}

// remoteSearchesAny is whether a Remote reroute searches natively for any
// of its models, which makes it one this reroute may search with.
func remoteSearchesAny(p provider.Provider) bool {
	return p.IsRemoteReroute() && slices.ContainsFunc(p.Available(), func(m catalog.Model) bool { return m.WebSearch == searchNative })
}

// searchableModel is a model of p that reroute may search with: a Gemini
// on a Google sign-in, one a Remote reroute searches natively for, one of
// searchModels or a plugin marks that searches by itself (partSearcher),
// any other
// provider's.
func searchableModel(p provider.Provider, model string) bool {
	switch {
	case googleAccount(p):
		return searchModel(model)
	case p.IsRemoteReroute():
		return remoteSearch(p, model) == searchNative
	case partSearcher(p):
		return searchesAlone(p, model)
	}
	return true
}

// webSearchOf is what this reroute's list tells another reroute of how it
// searches for e (remoteSearch): reroute is whether it has a searcher.
func webSearchOf(e provider.Entry, reroute bool) string {
	p := e.Provider
	if e.Group == "" {
		if p.IsRemoteReroute() && remoteSearch(p, e.Model) == searchNative || codeAssistSearches(p, provider.CodeAssist, e.Model) {
			return searchNative
		}
		for _, proto := range p.Speaks() {
			if searchesItself(p, proto) || modelSearches(p, proto, e.Model) {
				return searchNative
			}
		}
	}
	if reroute || searchesOwn(p) {
		return searchReroute
	}
	return ""
}

// markSearching marks a request to a remote reroute made for a search.
func markSearching(ctx context.Context, req *http.Request) {
	if searching(ctx) {
		req.Header.Set(SearchingHeader, "1")
	}
}

// searchingFrom is whether a request is a search another reroute made.
func searchingFrom(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("User-Agent"), "reroute/") && r.Header.Get(SearchingHeader) != ""
}
