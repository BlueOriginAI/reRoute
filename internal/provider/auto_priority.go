package provider

import (
	"cmp"
	"slices"
	"strings"
)

// SetAutoPriority is disabled now that automatic groups are removed.
func SetAutoPriority(id string, order []string) error {
	return errGroupsRemoved
}

// AddAutoMember is disabled now that automatic groups are removed.
func AddAutoMember(id, member string) error {
	return errGroupsRemoved
}

// RemoveAutoMember is disabled now that automatic groups are removed.
func RemoveAutoMember(id, member string) error {
	return errGroupsRemoved
}

func memberProvider(member string) string {
	id, _, _ := strings.Cut(member, "/")
	return id
}

func (g *Group) applyPriority(order []string) {
	if len(order) == 0 {
		return
	}
	rankMember := make(map[string]int, len(order))
	rankProvider := make(map[string]int, len(order))
	for i, item := range order {
		r := len(order) - i
		if strings.Contains(item, "/") {
			rankMember[item] = r
		} else {
			rankProvider[item] = r
		}
	}
	rankOf := func(member string) int {
		if r, ok := rankMember[member]; ok {
			return r
		}
		return rankProvider[memberProvider(member)]
	}
	slices.SortStableFunc(g.Members, func(a, b string) int {
		return cmp.Compare(rankOf(b), rankOf(a))
	})
	g.Priority = true
	g.Routing = Ordered
	// A previous fallback must not stay first once the preferred provider
	// is ready. Existing per-request constraints still filter candidates.
	g.Affinity = AffinityOff
}
