package domain

import "strings"

// NameProfile holds the name claims of a user's access token, under their OIDC names. Clients
// build the shown name from it; the server never applies the display rule itself. Absent claims
// are empty and left out of responses.
type NameProfile struct {
	Name                string `bson:"name,omitempty" json:"name,omitempty"`
	GivenName           string `bson:"given_name,omitempty" json:"given_name,omitempty"`
	FamilyName          string `bson:"family_name,omitempty" json:"family_name,omitempty"`
	MiddleName          string `bson:"middle_name,omitempty" json:"middle_name,omitempty"`
	Nickname            string `bson:"nickname,omitempty" json:"nickname,omitempty"`
	NamePreference      string `bson:"name_preference,omitempty" json:"name_preference,omitempty"`             // full_name or nickname
	NameOrderPreference string `bson:"name_order_preference,omitempty" json:"name_order_preference,omitempty"` // given_family or family_given
}

// HasName reports whether there is a name to show; the preferences alone are none.
func (p NameProfile) HasName() bool {
	return p.Name != "" || p.GivenName != "" || p.FamilyName != "" || p.Nickname != ""
}

// SearchNames returns the forms a client may show the name in, without spaces, so that a search
// for a name as it is shown finds the person whichever order they chose.
func (p NameProfile) SearchNames() []string {
	var out []string
	for _, n := range []string{p.Nickname, p.GivenName + p.MiddleName + p.FamilyName, p.FamilyName + p.MiddleName + p.GivenName} {
		if n = WithoutSpaces(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// WithoutSpaces removes all white space from s.
func WithoutSpaces(s string) string { return strings.Join(strings.Fields(s), "") }
