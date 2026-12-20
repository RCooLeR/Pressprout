package builtinmodules

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestRegistry(t *testing.T) {
	all := All()
	if len(all) != 20 {
		t.Fatalf("built-in modules: %d", len(all))
	}
	seen := map[string]bool{}
	for _, m := range all {
		if m.ID == "" || strings.Contains(m.ID, ".") || seen[m.ID] || m.Title == "" || m.Description == "" {
			t.Fatalf("invalid module %+v", m)
		}
		seen[m.ID] = true
		for _, dep := range m.Dependencies {
			if !Known(dep) || dep == m.ID {
				t.Fatalf("%s depends on %q", m.ID, dep)
			}
		}
	}
	if got := Defaults().IDs(); !slices.Equal(got, []string{AegrailGate, Analytics, Collaboration}) {
		t.Fatalf("defaults %v", got)
	}
	if _, _, missing := Defaults().Missing(); missing {
		t.Fatal("the defaults miss a dependency")
	}
	if len(Everything().IDs()) != len(all) {
		t.Fatal("everything is not every module")
	}
	if !slices.Equal(Dependents(APIKeys), []string{Agents}) {
		t.Fatalf("dependents of api-keys: %v", Dependents(APIKeys))
	}
	if id, ok := ForCapability("forms"); !ok || id != Forms {
		t.Fatal("forms owns the forms capability")
	}
	if _, ok := ForCapability("content"); ok {
		t.Fatal("content is core")
	}
	all[0].Dependencies = append(all[0].Dependencies, "mutated")
	if slices.Contains(All()[0].Dependencies, "mutated") {
		t.Fatal("All returned shared slices")
	}
}

func TestSet(t *testing.T) {
	var s Set
	if s.On(Forms) || s.On("vendor.module") || s.With("unknown", true) != s {
		t.Fatal("an empty set or unknown ID")
	}
	s = s.With(Forms, true).With(Sections, true)
	if !s.On(Forms) || !s.On(Sections) || s.On(Discussion) || s.String() != "forms,sections" {
		t.Fatalf("set %v", s)
	}
	if s.With(Forms, false).On(Forms) {
		t.Fatal("turned off")
	}
	flags := s.Flags()
	if len(flags) != len(All()) || !flags[Forms] || flags[Discussion] {
		t.Fatalf("flags %v", flags)
	}
	if s != (Set{}).With(Sections, true).With(Forms, true) {
		t.Fatal("sets compare by content")
	}
}

func TestParse(t *testing.T) {
	s, err := Parse(" forms, analytics ,,")
	if err != nil || s.String() != "analytics,forms" {
		t.Fatalf("parse: %v %v", s, err)
	}
	if s, err := Parse(""); err != nil || len(s.IDs()) != 0 {
		t.Fatal("an empty list turns everything off")
	}
	var unknown *UnknownError
	if _, err := Parse("forms,blog"); !errors.As(err, &unknown) || unknown.ID != "blog" {
		t.Fatalf("unknown module: %v", err)
	}
	var dependency *DependencyError
	if _, err := Parse("agents"); !errors.As(err, &dependency) || dependency.Module != Agents || dependency.Dependency != APIKeys {
		t.Fatalf("missing dependency: %v", err)
	}
	if _, err := Parse("agents,api-keys"); err != nil {
		t.Fatal(err)
	}
}
