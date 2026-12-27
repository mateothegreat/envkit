package dotfiles

import (
	"testing"

	dfpkg "github.com/mateothegreat/envkit/envkit/dotfiles"
)

func selectionFixture() []*dfpkg.Dotfile {
	return []*dfpkg.Dotfile{
		{Name: "a", Profiles: map[string]*dfpkg.Profile{"dev": {}}},
		{Name: "b", Profiles: map[string]*dfpkg.Profile{"prod": {}}},
		{Name: "c"},
	}
}

func names(ds []*dfpkg.Dotfile) []string {
	var out []string
	for _, d := range ds {
		out = append(out, d.Name)
	}
	return out
}

func TestSelectDotfilesNoArgsIsAll(t *testing.T) {
	got, err := selectDotfiles(selectionFixture(), nil, "")
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, %v; want all three", names(got), err)
	}
}

func TestSelectDotfilesByProfile(t *testing.T) {
	got, err := selectDotfiles(selectionFixture(), nil, "dev")
	if err != nil || len(got) != 1 || got[0].Name != "a" {
		t.Fatalf("got %v, %v; want only a", names(got), err)
	}
}

func TestSelectDotfilesNamesAndProfile(t *testing.T) {
	got, err := selectDotfiles(selectionFixture(), []string{"b", "a"}, "prod")
	if err != nil || len(got) != 1 || got[0].Name != "b" {
		t.Fatalf("got %v, %v; want only b", names(got), err)
	}
}

func TestSelectDotfilesUnknownProfileFails(t *testing.T) {
	if _, err := selectDotfiles(selectionFixture(), nil, "staging"); err == nil {
		t.Fatal("expected error for a profile no dotfile defines")
	}
}

func TestSelectDotfilesUnknownNameFails(t *testing.T) {
	if _, err := selectDotfiles(selectionFixture(), []string{"zzz"}, ""); err == nil {
		t.Fatal("expected error for an unknown name")
	}
}
