package domain

import "testing"

func TestEffectiveSubgroup(t *testing.T) {
	sgs := []Subgroup{
		{ID: "a", Name: "Alpha", Active: true},
		{ID: "b", Name: "Beta", Active: true},
		{ID: "x", Name: "Gone", Active: false},
	}
	tests := []struct {
		name        string
		manual, sso string
		want        string
	}{
		{"none", "", "", ""},
		{"manual only", "a", "", "a"},
		{"sso only", "", "b", "b"},
		{"manual beats sso", "a", "b", "a"},
		{"cleared manual falls back to sso", "", "b", "b"},
		{"inactive manual falls back to sso", "x", "b", "b"},
		{"inactive sso counts as none", "", "x", ""},
		{"both inactive", "x", "x", ""},
		{"unknown ids", "zz", "yy", ""},
		{"inactive manual, no sso", "x", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EffectiveSubgroup(sgs, tt.manual, tt.sso); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestResolveSubgroup(t *testing.T) {
	sgs := []Subgroup{
		{ID: "a", Name: "Software", Aliases: []string{"SW Team"}, Active: true},
		{ID: "x", Name: "Old", Aliases: []string{"Legacy"}, Active: false},
	}
	tests := []struct{ value, want string }{
		{"software", "a"}, {"SW team", "a"}, {"Old", ""}, {"legacy", ""}, {"nope", ""}, {"", ""},
	}
	for _, tt := range tests {
		if got := ResolveSubgroup(sgs, tt.value); got != tt.want {
			t.Errorf("ResolveSubgroup(%q)=%q want %q", tt.value, got, tt.want)
		}
	}
}
