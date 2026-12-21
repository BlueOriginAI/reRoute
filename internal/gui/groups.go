package gui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/remocode/reroute/internal/agent"
	"github.com/remocode/reroute/internal/provider"
	"github.com/remocode/reroute/internal/settings"
)

// groupsJSON lists the routing groups the user made and providers with
// account or key pools.
type groupsJSON struct {
	Groups []groupJSON `json:"groups"`
	Models []modelRef  `json:"models"`
	Pools  []poolJSON  `json:"pools"`
	// Found: reroute finds groups on its own (provider.AutoGroupsOn)
	Found bool `json:"found"`
	// Moved: the agents turning found groups off moved off one of them,
	// to its model from one provider (agent.Reseat)
	Moved []agent.Move `json:"moved,omitempty"`
}

type groupJSON struct {
	provider.Group
	Ready bool         `json:"ready"` // a member is: agents can pick it
	Info  []memberJSON `json:"memberInfo"`
	// Offers: the reasoning levels agents are offered for it; Shared: those
	// its members have in common, which it offers unless it names its own
	Offers []string `json:"offers"`
	Shared []string `json:"shared"`
	// Ref is the public model ID agents can select.
	Ref string `json:"ref"`
	// Exposed: other computers may use the group, switched at the Gateway
	// page (provider.GroupExposed)
	Exposed bool `json:"exposed"`
}

type memberJSON struct {
	ID       string `json:"id"`
	Ready    bool   `json:"ready"`
	Provider string `json:"provider,omitempty"`
	Name     string `json:"name,omitempty"` // the provider's
	Icon     string `json:"icon,omitempty"`
	Model    string `json:"model,omitempty"` // what the vendor is asked for
	On       int    `json:"on"`              // its keys or accounts on
	// ProviderOff: its provider is switched off, so the group skips it
	// until it is on again; Provider, Name, Icon and Model are still said
	ProviderOff bool `json:"providerOff,omitempty"`
	CanFast     bool `json:"canFast,omitempty"`
	// OwnFast: that fast mode is asked of a provider the user added by its
	// address, which may or may not serve it (provider.OwnFast, #1615)
	OwnFast bool `json:"ownFast,omitempty"`
	// Efforts lists the reasoning levels the provider offers for this model.
	Efforts []string `json:"efforts,omitempty"`
	// Model context and image support, when known.
	Context int  `json:"context,omitempty"`
	Images  bool `json:"images,omitempty"`
	// ImagesUnknown: nothing was read of its images either way, so it counts
	// text-only for a describer (gateway.blindTo) without its list having
	// said it takes none. Sent only when true: a model reroute has an answer
	// for carries no such key, which is what the page reads as known (its
	// own `images` decides then). Named apart from the Gateway page's
	// `imageSet`, which means the user answered for the model themselves
	ImagesUnknown bool `json:"imagesUnknown,omitempty"`
}

type modelRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	PName    string `json:"providerName"`
	Icon     string `json:"icon,omitempty"`
	Context  int    `json:"context,omitempty"` // the tokens it takes, when known
	// Efforts: the model's reasoning levels, when known — those a group's
	// member of it may be fixed at
	Efforts []string `json:"efforts,omitempty"`
	// CanFast: a group's member of it may be sent in its vendor's fast
	// mode (provider.CanFast)
	CanFast bool `json:"canFast,omitempty"`
	// OwnFast: asked of a provider the user added by its address, which may
	// or may not serve it (provider.OwnFast, #1615)
	OwnFast bool `json:"ownFast,omitempty"`
	// Images: agents are told it takes images (provider.Entry.Images); a
	// group's editor says of each member what it says of it (#756).
	// ImagesUnknown: nothing was read of it either way (imagesUnknown),
	// sent only when true
	Images        bool `json:"images,omitempty"`
	ImagesUnknown bool `json:"imagesUnknown,omitempty"`
	// Sub: a subscription account serves it (Provider.Account), so a
	// group's classifier set to it asks that subscription at every turn,
	// which the Routing page says (#1839)
	Sub bool `json:"sub,omitempty"`
	// VendorPicks: an image model whose vendor picks the model itself,
	// whichever is named (a ChatGPT account's, #1865), which Settings ›
	// Images says
	VendorPicks bool `json:"vendorPicks,omitempty"`
	// Exposed: other computers may name it at the gateway, switched on at
	// the Gateway page (provider.ModelExposed); sent only when true
	Exposed bool `json:"exposed,omitempty"`
}

// servedRef is a served model as the Routing page lists it
func servedRef(e provider.Entry) modelRef {
	return modelRef{ID: e.ID, Name: e.Name, Provider: e.Provider.ID, PName: e.Provider.Name, Icon: e.Provider.Icon, Context: e.Context, Efforts: e.Efforts, CanFast: provider.CanFast(e.Provider, e.Model), OwnFast: provider.OwnFast(e.Provider, e.Model), Images: seesImages(e), ImagesUnknown: imagesUnknown(e), Sub: e.Provider.Account != nil}
}

type poolJSON struct {
	Provider string   `json:"provider"`
	Name     string   `json:"name"`
	Icon     string   `json:"icon,omitempty"`
	Kind     string   `json:"kind"` // "account" or "key"
	Who      []string `json:"who"`
	Routing  string   `json:"routing"`
	Affinity string   `json:"affinity"`
	Sink     bool     `json:"sink,omitempty"` // provider.Provider.Sink
	// Protocol: the one its keys are made for, when the provider's keys are
	// made for more than one — each protocol's keys are a pool of their own
	Protocol provider.Protocol `json:"protocol,omitempty"`
}

// seesImages is whether agents are told the model takes images: its list
// says so, and nothing said otherwise (provider.Entry).
func seesImages(e provider.Entry) bool { return e.Images && (e.ImageInput == nil || *e.ImageInput) }

// imagesUnknown is whether nothing was read of the model's images either way:
// no list said so, and what reroute reads of it doesn't say it sees. Such a
// model counts text-only for a describer (gateway.blindTo), which is not its
// list saying it takes none, and the page says unknown rather than text-only.
func imagesUnknown(e provider.Entry) bool { return e.ImageInput == nil && !e.Images }

// onOf is who a provider's requests spread over: its accounts, by the
// name the user gave each (provider.AccountShown), or keys.
func onOf(p provider.Provider) (kind string, who []string) {
	if p.Account != nil {
		who = append(who, p.AccountShown(p.Account.User))
		for _, q := range p.AlsoOn() {
			who = append(who, p.AccountShown(q.Account.User))
		}
		return "account", who
	}
	for _, k := range p.KeysOn() {
		n := k.Name
		if n == "" {
			n = provider.Mask(k.Key)
		}
		who = append(who, n)
	}
	return "key", who
}

// keyPools is a provider's keys by the protocol they're made for, as the
// gateway routes over them: keys made for different protocols are not one
// pool (gateway.perKeyOf).
func keyPools(p provider.Provider) []poolJSON {
	var out []poolJSON
	at := map[provider.Protocol]int{}
	for _, k := range p.KeysOn() {
		if len(p.WithKey(k).Speaks()) == 0 {
			continue // made for a protocol this provider has no endpoint for
		}
		i, ok := at[k.Protocol]
		if !ok {
			i = len(out)
			at[k.Protocol] = i
			out = append(out, poolJSON{Protocol: k.Protocol})
		}
		n := k.Name
		if n == "" {
			n = provider.Mask(k.Key)
		}
		out[i].Who = append(out[i].Who, n)
	}
	return out
}

// clockJSON is a computer's time zone: its IANA name when it has one,
// and how far ahead of UTC it is now, in seconds.
func groupsState() groupsJSON {
	out := groupsJSON{Groups: []groupJSON{}, Models: []modelRef{}, Pools: []poolJSON{}, Found: provider.AutoGroupsOn()}
	entries := map[string]provider.Entry{}
	for _, e := range provider.Served() {
		entries[e.ID] = e
		if e.Group == "" {
			m := servedRef(e)
			m.Exposed = provider.ModelExposed(e.ID)
			out.Models = append(out.Models, m)
		}
	}
	for _, g := range provider.Groups() {
		e := entries[g.Ref()]
		gj := groupJSON{Group: g, Ref: g.Ref(), Info: []memberJSON{}, Offers: e.Efforts, Shared: e.Shared, Exposed: provider.GroupExposed(g.ID)}
		for _, id := range g.Members {
			m := memberJSON{ID: id}
			if e, ok := entries[id]; ok {
				p := e.Provider
				_, who := onOf(p)
				m.Ready, m.Provider, m.Name, m.Icon, m.Model, m.On = true, p.ID, p.Name, p.Icon, e.Model, max(len(who), 1)
				m.Context, m.Images, m.ImagesUnknown, m.Efforts = e.Context, seesImages(e), imagesUnknown(e), e.Efforts
				m.CanFast, m.OwnFast = provider.CanFast(p, e.Model), provider.OwnFast(p, e.Model)
				gj.Ready = true
			} else if pid, model, ok := strings.Cut(id, "/"); ok {
				if p, err := provider.Find(pid); err == nil {
					m.ProviderOff, m.Provider, m.Name, m.Icon, m.Model = !p.On(), p.ID, p.Name, p.Icon, model
				}
			}
			gj.Info = append(gj.Info, m)
		}
		out.Groups = append(out.Groups, gj)
	}
	for _, p := range provider.All() {
		if !p.On() {
			continue
		}
		if kind, who := onOf(p); kind == "account" && len(who) > 1 {
			out.Pools = append(out.Pools, poolJSON{Provider: p.ID, Name: p.Name, Icon: p.Icon, Kind: kind, Who: who, Routing: p.Routing, Affinity: p.Affinity, Sink: p.Sink})
			continue
		}
		pools := keyPools(p)
		for _, kp := range pools {
			if len(kp.Who) > 1 {
				kp.Provider, kp.Name, kp.Icon, kp.Kind, kp.Routing, kp.Affinity, kp.Sink = p.ID, p.Name, p.Icon, "key", p.Routing, p.Affinity, p.Sink
				if len(pools) == 1 {
					kp.Protocol = ""
				}
				out.Pools = append(out.Pools, kp)
			}
		}
	}
	return out
}

// keepUnshown is in with what the page doesn't show kept from the group it
// edits: the Gateway page's editor sends the name and members alone, so a
// rename or a model added leaves the group's routing, rules, patterns,
// weights and the rest as they were.
func keepUnshown(in provider.Group) provider.Group {
	if in.ID != "" {
		for _, g := range provider.Groups() {
			if g.ID != in.ID {
				continue
			}
			in.Match = g.Match
			in.Routing = g.Routing
			in.Affinity = g.Affinity
			in.Sink = g.Sink
			in.FirstToken = g.FirstToken
			in.Patience = g.Patience
			in.Off = g.Off
			in.Pick = g.Pick
			in.Rules = g.Rules
			in.Classifier = g.Classifier
			in.Effort = g.Effort
			in.Context = g.Context
			in.Levels = g.Levels
			in.Fast = g.Fast
			in.Weights = g.Weights
			in.Family = g.Family
			in.Unlists = g.Unlists
			return in
		}
	}
	// A group saved from the Gateway page tries its members in the order
	// listed by default until switched to Smart.
	if in.Routing == "" {
		in.Routing = provider.Ordered
	}
	return in
}

func groupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/groups", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Cache-Control", "no-store")
		writeJSON(rw, groupsState())
	})
	mux.HandleFunc("POST /api/groups/{action}", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Cache-Control", "no-store")
		var body struct {
			provider.Group
			// On switches a group off (SwitchGroup): it stays as it is,
			// but is offered to no agent and answers no request.
			On *bool `json:"on"`
			// Order is the groups by id, in the order the page lists them
			// and /v1/models follows (SetGroupOrder).
			Order []string `json:"order"`
			// IDs removes several groups at once, all or none.
			IDs []string `json:"ids"`
			// Kind is what expose switches: a "group" or a "model".
			Kind string `json:"kind"`
			// Routing is how the group routes (route): "" smartly, or
			// "order", its members in the order saved.
			Routing string `json:"routing"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(rw, r.Body, 64<<10)).Decode(&body); err != nil {
			fail(rw, err)
			return
		}
		in := body.Group
		var err error
		switch r.PathValue("action") {
		case "save":
			err = provider.SaveGroup(keepUnshown(in))
		case "delete":
			if len(body.IDs) > 0 {
				err = provider.DeleteGroups(body.IDs)
			} else {
				err = provider.DeleteGroup(strings.TrimSpace(in.ID))
			}
		case "switch":
			if body.On == nil {
				err = errors.New("on must be true or false")
			} else {
				err = provider.SwitchGroup(strings.TrimSpace(in.ID), *body.On)
			}
		case "arrange":
			err = provider.SetGroupOrder(body.Order)
		case "route":
			err = provider.SetGroupRouting(strings.TrimSpace(in.ID), strings.TrimSpace(body.Routing))
		case "expose":
			if body.On == nil {
				err = errors.New("on must be true or false")
				break
			}
			id := strings.TrimSpace(in.ID)
			switch body.Kind {
			case "group":
				if id == "" {
					err = errors.New("a group is needed")
					break
				}
				err = settings.SetExposedGroup(id, *body.On)
			case "model":
				if id == "" {
					err = errors.New("a model is needed")
					break
				}
				err = settings.SetExposedModel(id, *body.On)
			default:
				err = errors.New("kind must be group or model")
			}
		default:
			http.NotFound(rw, r)
			return
		}
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, groupsState())
	})
}
