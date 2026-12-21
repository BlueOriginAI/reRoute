package plugin

import "encoding/json"

// withLegacyKey reads plugin manifests written for rebar or magpie under
// reroute's name. An explicit reroute manifest wins; otherwise rebar takes
// precedence over magpie when both legacy keys are present.
//
// Anything else is handed back untouched: a file that doesn't parse, one
// with no manifest at all, or one that names both, which keeps its own.
func withLegacyKey(b []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return b
	}
	if _, ok := m["reroute"]; ok {
		return b
	}
	old, ok := m["rebar"]
	if !ok {
		old, ok = m["magpie"]
	}
	if !ok {
		return b
	}
	m["reroute"] = old
	out, err := json.Marshal(m)
	if err != nil {
		return b
	}
	return out
}
