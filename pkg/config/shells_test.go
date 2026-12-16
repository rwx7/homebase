package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeShells(t *testing.T) {
	cases := map[string]struct {
		declared []string
		want     []string
	}{
		// an absent key is every shell, spelled the way a template reads it
		"absent":        {nil, []string{AllShells}},
		"empty list":    {[]string{}, []string{AllShells}},
		"ALL":           {[]string{AllShells}, []string{AllShells}},
		"lowercase all": {[]string{"all"}, []string{AllShells}},
		// ALL anywhere in the list wins, so ["ALL","zsh"] and ["ALL"] mean one
		// thing and a template can read the first element
		"ALL wins":        {[]string{"zsh", AllShells}, []string{AllShells}},
		"names kept":      {[]string{"zsh", "zsh", "bash"}, []string{"zsh", "bash"}},
		"entries trimmed": {[]string{" zsh "}, []string{"zsh"}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := NormalizeShells(tc.declared); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("NormalizeShells(%v) = %v, want %v", tc.declared, got, tc.want)
			}
		})
	}
}

func TestIsAllShells(t *testing.T) {
	for _, name := range []string{"ALL", "all", "All"} {
		if !IsAllShells(name) {
			t.Errorf("IsAllShells(%q) = false, want true", name)
		}
	}

	// A glob is not a shell word: the shell expands it before homebase sees it,
	// so homebase refuses it instead of guessing what it stood for.
	for _, name := range []string{"", "*", "zsh", "bash", "alley", " all"} {
		if IsAllShells(name) {
			t.Errorf("IsAllShells(%q) = true, want false", name)
		}
	}
}

func TestValidateShellsRejectsGlobStar(t *testing.T) {
	dir := "/home/u/.dotfiles/zsh"

	for _, declared := range [][]string{{"*"}, {"zsh", "*"}} {
		err := validateShells(dir, declared)
		if err == nil {
			t.Fatalf("validateShells(%v) = nil, want an error", declared)
		}
		for _, want := range []string{"shells", "*", "ALL", dir} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not name %q for %v", err, want, declared)
			}
		}
	}

	// ALL mixed with names is not an error: NormalizeShells collapses it.
	if err := validateShells(dir, []string{AllShells, "zsh"}); err != nil {
		t.Errorf("validateShells with ALL mixed in = %v, want nil", err)
	}

	// The rejections the wildcard era already had must survive it.
	for _, declared := range [][]string{{}, {"   "}, {"fish/bin"}} {
		if err := validateShells(dir, declared); err == nil {
			t.Errorf("validateShells(%v) = nil, want an error", declared)
		}
	}
}

// TestUnknownShells is the warning list: names homebase has no templates for stay
// legal and get said out loud, and ALL is an intent rather than a missing install.
func TestUnknownShells(t *testing.T) {
	known := []string{"bash", "zsh"}

	// The order of the declaration is kept, so the warning names the list the
	// user wrote rather than a sorted surprise.
	if got := unknownShells(known, []string{"zsh", "fish", "ZSH"}); !reflect.DeepEqual(got, []string{"fish", "ZSH"}) {
		t.Errorf("unknownShells = %v, want [fish ZSH]", got)
	}

	// No known list means no opinion to warn about.
	if got := unknownShells(nil, []string{"fish"}); got != nil {
		t.Errorf("unknownShells with no known list = %v, want nil", got)
	}

	// ALL is an intent, not a missing install.
	if got := unknownShells(known, []string{AllShells}); got != nil {
		t.Errorf("unknownShells([ALL]) = %v, want nil", got)
	}
}

func TestValidateShells(t *testing.T) {
	dir := "/home/u/.dotfiles/zsh"

	cases := map[string]struct {
		declared []string
		wantErr  bool
		names    []string
	}{
		"absent":         {nil, false, nil},
		"one shell":      {[]string{"bash"}, false, nil},
		"two shells":     {[]string{"bash", "zsh"}, false, nil},
		"ALL":            {[]string{AllShells}, false, nil},
		"ALL with names": {[]string{AllShells, "zsh"}, false, nil},
		// a shell homebase has no templates for is legal: the repo is synced
		// onto machines that do have it
		"unknown name": {[]string{"fish"}, false, nil},

		// an empty list says "nowhere", which is what disabling is for
		"empty list":  {[]string{}, true, []string{"empty"}},
		"glob star":   {[]string{"*"}, true, []string{"*", AllShells}},
		"empty entry": {[]string{""}, true, []string{dir}},
		"blank entry": {[]string{"   "}, true, []string{dir}},
		"path entry":  {[]string{"../zsh"}, true, []string{"../zsh"}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateShells(dir, tc.declared)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("validateShells(%v) = %v, want nil", tc.declared, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateShells(%v) = nil, want an error", tc.declared)
			}
			for _, want := range append(tc.names, dir) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not name %q", err, want)
				}
			}
		})
	}
}
