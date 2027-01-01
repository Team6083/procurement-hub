package domain

// ResolveSubgroup returns the id of the active subgroup whose name or alias equals value,
// compared by NameKey (case-insensitive). It returns "" when there is none. Inactive
// subgroups never match.
func ResolveSubgroup(subgroups []Subgroup, value string) string {
	key := NameKey(value)
	if key == "" {
		return ""
	}
	for _, g := range subgroups {
		if !g.Active {
			continue
		}
		if NameKey(g.Name) == key {
			return g.ID
		}
		for _, a := range g.Aliases {
			if NameKey(a) == key {
				return g.ID
			}
		}
	}
	return ""
}

// EffectiveSubgroup is the default subgroup of a member: the manual choice if it is set and
// active, else the SSO one if it is set and active, else "" (none).
func EffectiveSubgroup(subgroups []Subgroup, manual, sso string) string {
	for _, id := range []string{manual, sso} {
		if id == "" {
			continue
		}
		for _, g := range subgroups {
			if g.ID == id && g.Active {
				return id
			}
		}
	}
	return ""
}
