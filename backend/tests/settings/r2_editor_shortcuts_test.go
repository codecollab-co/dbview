package settings_test

import (
	"context"
	"slices"
	"testing"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
)

func TestShortcutDefaultsAreCanonicalAndConflictFree(t *testing.T) {
	if len(settings.Shortcuts) != 42 {
		t.Fatalf("%d shortcuts", len(settings.Shortcuts))
	}
	seen := map[string]string{}
	for _, r := range settings.Shortcuts {
		if r.Default == "" {
			continue
		}
		got, err := settings.CanonicalBinding(r.Default)
		if err != nil || got != r.Default {
			t.Errorf("%s default %q is not canonical: %q %v", r.ID, r.Default, got, err)
		}
		// Same binding in an overlapping scope would make the second row impossible to restore with Reset.
		for id, other := range seen {
			if id == r.Default && (other == r.Scope || other == "global" || r.Scope == "global") {
				t.Errorf("default %s of %s collides with another row of scope %s", r.Default, r.ID, other)
			}
		}
		seen[r.Default] = r.Scope
	}
}

func TestCanonicalBinding(t *testing.T) {
	for in, want := range map[string]string{
		"cmd+shift+k": "Mod+Shift+K", "Ctrl+Alt+f": "Ctrl+Alt+F", "mod+enter": "Mod+Enter", " f5 ": "F5",
		"Shift+Mod+,": "Mod+Shift+,",
	} {
		if got, err := settings.CanonicalBinding(in); err != nil || got != want {
			t.Errorf("%q -> %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"K", "", "Mod+", "Mod+Banana", "Mod+Shift", "Mod+K+L", "Shift+K", "😀"} {
		if _, err := settings.CanonicalBinding(bad); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
}

func TestShortcutSetConflictForceAndReset(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	list, err := s.ListShortcuts(ctx)
	if err != nil || len(list) != 42 {
		t.Fatalf("%d %v", len(list), err)
	}
	// editor.format owns Mod+L; taking it for editor.run conflicts, and the scope rule lets a results command share one.
	if _, _, err := s.SetShortcut(ctx, "editor.run", "Mod+L", false); errs.CodeOf(err) != errs.Conflict {
		t.Fatalf("conflict: %v", err)
	}
	e, unbound, err := s.SetShortcut(ctx, "editor.run", "Mod+L", true)
	if err != nil || e.Binding != "Mod+L" || !slices.Equal(unbound, []string{"editor.format"}) {
		t.Fatalf("force: %+v %v %v", e, unbound, err)
	}
	list, _ = s.ListShortcuts(ctx)
	for _, x := range list {
		if x.ID == "editor.format" && x.Binding != "" {
			t.Fatalf("format still bound: %+v", x)
		}
	}
	if _, _, err := s.SetShortcut(ctx, "no.such", "F5", false); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("unknown: %v", err)
	}
	if _, _, err := s.SetShortcut(ctx, "editor.run", "Mod+Mod", false); errs.CodeOf(err) != errs.InvalidArgument {
		t.Fatalf("invalid: %v", err)
	}
	// Setting the binding it already has is not a conflict with itself.
	if _, _, err := s.SetShortcut(ctx, "editor.run", "Mod+L", false); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetShortcuts(ctx, ""); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListShortcuts(ctx)
	for _, x := range list {
		if x.Binding != x.Default {
			t.Fatalf("not reset: %+v", x)
		}
	}
}

func TestEditorSettingsValidateAndReset(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	list, err := s.ListEditor(ctx)
	if err != nil || len(list) != 17 {
		t.Fatalf("%d %v", len(list), err)
	}
	for _, c := range []struct{ key, val string }{
		{"editor.fontSize", "17"}, {"editor.lineHeight", "1.8"}, {"editor.minimap", "true"}, {"editor.keywordCase", "lower"},
		{"editor.theme", "dark"}, {"editor.fontFamily", `"JetBrains Mono", monospace`}, {"editor.stickyScroll", "3"},
	} {
		if e, err := s.Set(ctx, c.key, c.val); err != nil || e.Value != c.val || e.Source != "stored" {
			t.Errorf("%s=%s: %+v %v", c.key, c.val, e, err)
		}
	}
	for _, c := range []struct{ key, val string }{
		{"editor.fontSize", "4"}, {"editor.fontSize", "x"}, {"editor.lineHeight", "9"}, {"editor.minimap", "maybe"},
		{"editor.keywordCase", "Title"}, {"editor.theme", "neon"}, {"editor.fontFamily", "a;b{}"}, {"editor.tabSize", "0"},
	} {
		if _, err := s.Set(ctx, c.key, c.val); errs.CodeOf(err) != errs.InvalidArgument {
			t.Errorf("%s=%s accepted: %v", c.key, c.val, err)
		}
	}
	if err := s.ResetEditor(ctx, "editor.fontSize"); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(ctx, "editor.fontSize"); e.Source != "default" || e.Value != "13" {
		t.Fatalf("%+v", e)
	}
	if e, _ := s.Get(ctx, "editor.minimap"); e.Value != "true" {
		t.Fatalf("a single reset must not touch other keys: %+v", e)
	}
	if err := s.ResetEditor(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(ctx, "editor.minimap"); e.Source != "default" {
		t.Fatalf("%+v", e)
	}
	if err := s.ResetEditor(ctx, "query.limit"); errs.CodeOf(err) != errs.NotFound {
		t.Fatalf("a reset of a non-editor key: %v", err)
	}
}
