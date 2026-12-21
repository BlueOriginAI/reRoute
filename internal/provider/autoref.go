package provider

// The id agents are given for a group reroute found (ZeroClover on X): "auto/<model>",
// the model's own id as a vendor spells it (auto/claude-opus-5.5), so that a
// client reading the part after the slash as a model id — as models.dev keys
// its models — knows the model. It was "group/auto-<slug>" (Slug's, dots
// dashed), which nothing outside reroute could read, and that id is still
// served as it was, forever: agents' configs, gateway keys, saved groups and
// rules hold it.
//
// Inside reroute a found group stays "group/auto-<slug>": providers.json's
// members, rules and classifiers, the gateway's routing, a key's limits and
// the usage log keep that one id, so a group is counted under one name
// whichever an agent sent (CanonicalRef, taken back in the gateway before
// anything reads the request). The catalog lists the group by its public id
// (Group.Ref), so every list and config that is built from the catalog —
// /v1/models, the model lists written into agents, the pickers — names it so.
//
// "auto" is not a provider's id: Save and Rename refuse it, and a plugin
// that calls its provider auto is auto-plugin (PluginID). One of the user's
// own saved as "auto" before keeps its models: while it is there, auto/<x>
// is its model x, and found groups are listed as group/auto-<slug> as before
// (autoRefsOn).

import (
	"errors"
	"slices"
	"strings"
)

// AutoPrefix starts the id agents are given for a group reroute found:
// "auto/<model>".
const AutoPrefix = "auto/"

// autoID is the provider id that would take auto/<model> for its own.
const autoID = "auto"

// errAutoID refuses "auto" as a new provider's id: auto/<model> names the
// groups reroute finds.
var errAutoID = errors.New(`"auto" starts the ids of the groups reroute finds (auto/<model>); pick another id`)

// autoRefsOn reports whether auto/<model> names found groups: unless the
// user has a provider of their own with the id "auto", saved before the
// id was kept for found groups, whose models it stays.
func autoRefsOn() bool { return !customIDs()[autoID] }

// AutoRefsOn is autoRefsOn, for the packages that spell a group's id.
func AutoRefsOn() bool { return autoRefsOn() }

// autoGroupOfRef is the group id auto/<model> names, model as any vendor
// spells it: the id reroute gives the group it finds for the model
// (AutoGroupID).
func autoGroupOfRef(model string) string { return AutoGroupID(model) }

// IsGroupRef reports whether ref names a routing group: group/<id>, or a
// found group's auto/<model>.
func IsGroupRef(ref string) bool {
	_, ok := GroupIDOf(ref)
	return ok
}

// CanonicalRef is ref as reroute keeps it: a found group's auto/<model> as
// group/auto-<slug>, an effort after it (":high") and Claude Code's [1m]
// mark kept; any other ref as it is. The gateway takes a request's model
// back to it before key limits, routing and the usage log see it, so the
// two ids of one group are one.
func CanonicalRef(ref string) string {
	s := strings.TrimSpace(ref)
	s, marked := strings.CutSuffix(s, "[1m]")
	m, ok := strings.CutPrefix(s, AutoPrefix)
	if !ok || strings.TrimSpace(m) == "" || !autoRefsOn() {
		return ref
	}
	level := ""
	if i := strings.LastIndex(m, ":"); i > 0 && slices.Contains(MemberEfforts, strings.ToLower(m[i+1:])) {
		m, level = m[:i], ":"+strings.ToLower(m[i+1:])
	}
	gid := autoGroupOfRef(m)
	if gid == "auto-" {
		return ref
	}
	out := GroupPrefix + gid + level
	if marked {
		out += "[1m]"
	}
	return out
}

// canonicalRefs spells every model or group g names as reroute keeps it
// (CanonicalRef): a found group a picker listed as auto/<model> is stored
// as group/auto-<slug>, so its members, off and fast lists, weights, rules
// and classifier name it by one id. g's lists are its own (Group.own).
func (g *Group) canonicalRefs() {
	for _, l := range [][]string{g.Members, g.Off, g.Fast} {
		for i, v := range l {
			l[i] = CanonicalRef(v)
		}
	}
	for k, v := range g.Weights {
		if c := CanonicalRef(k); c != k {
			delete(g.Weights, k)
			g.Weights[c] = v
		}
	}
	for i := range g.Rules {
		g.Rules[i].MapUses(CanonicalRef)
	}
	g.Classifier = CanonicalRef(g.Classifier)
}

// SameRef reports whether a and b name the same model or group, a found
// group by either of its ids.
func SameRef(a, b string) bool {
	return a == b || CanonicalRef(a) == CanonicalRef(b)
}

// Ref is the id agents pick the group by: auto/<model> for a group reroute
// found (one with an auto-… id whose members are that model), its model
// spelt as a vendor spells it; group/<id> for any other, and for every
// group while a provider of the user's is called auto.
func (g Group) Ref() string {
	if g.Spelled != "" && autoRefsOn() {
		return AutoPrefix + g.Spelled
	}
	return GroupPrefix + g.ID
}

// PublicRef is the id agents are given for ref: a found group's
// group/auto-<slug> as its auto/<model> (Group.Ref), its effort and [1m]
// mark kept; any other ref as it is, a found group reroute has none of now
// too.
func PublicRef(ref string) string {
	s := strings.TrimSpace(ref)
	s, marked := strings.CutSuffix(s, "[1m]")
	gid, ok := strings.CutPrefix(s, GroupPrefix)
	if !ok || !strings.HasPrefix(gid, "auto-") || !autoRefsOn() {
		return ref
	}
	level := ""
	if i := strings.LastIndex(gid, ":"); i > 0 {
		gid, level = gid[:i], gid[i:]
	}
	g, ok := groupOf(Groups(), gid)
	if !ok || g.Spelled == "" {
		return ref
	}
	out := g.Ref() + level
	if marked {
		out += "[1m]"
	}
	return out
}

// lastPart is a model's id without a vendor's prefix: what follows its
// last slash, trimmed.
func lastPart(m string) string {
	m = strings.TrimSpace(m)
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	return m
}
