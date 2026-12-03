package settings

import (
	"context"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// ShortcutRow is one rebindable command. Scope decides which commands may share a binding: two commands
// conflict when they have the same binding and the same scope, or either is global.
type ShortcutRow struct {
	ID      string // "editor.run"; the setting is "shortcut.editor.run"
	Title   string
	Scope   string // global, workspace, editor or results
	Default string // canonical binding, "" for none
}

// Shortcuts is the table of keyboard shortcuts. Mod is Command on macOS and Control elsewhere.
var Shortcuts = []ShortcutRow{
	{"app.settings", "Open settings", "global", "Mod+,"},
	{"view.zoomIn", "Zoom in", "global", "Mod+="},
	{"view.zoomOut", "Zoom out", "global", "Mod+-"},
	{"view.zoomReset", "Reset zoom", "global", "Mod+0"},
	{"view.workspace", "Switch to the workspace", "global", "Mod+1"},
	{"view.dashboard", "Switch to the dashboards", "global", "Mod+2"},
	{"view.tasks", "Switch to the tasks", "global", "Mod+3"},
	{"console.close", "Close the current tab", "global", "Mod+W"},
	{"console.new", "New console", "global", "Mod+T"},
	{"console.reopen", "Reopen the closed tab", "global", "Mod+Shift+T"},
	{"palette", "Command palette", "global", "Mod+K"},
	{"ai.toggle", "Show or hide the AI assistant", "global", "Mod+Shift+A"},
	{"ai.newChat", "New AI chat", "global", "Mod+Shift+L"},
	{"explorer.toggle", "Show or hide the explorer", "global", "Mod+B"},

	{"tree.search", "Search the explorer", "workspace", "Mod+Shift+O"},
	{"files.openFolder", "Open a folder of SQL files", "workspace", "Mod+O"},
	{"files.addFolder", "Add a folder of SQL files", "workspace", "Mod+Alt+O"},
	{"files.open", "Open the selected file", "workspace", "Enter"},
	{"files.rename", "Rename", "workspace", "F2"},
	{"files.delete", "Delete", "workspace", "Backspace"},
	{"files.removeFolder", "Remove the folder from the workspace", "workspace", "Mod+Shift+Backspace"},
	{"files.newSql", "New SQL file", "workspace", "Mod+N"},
	{"files.newFolder", "New folder", "workspace", "Mod+Shift+N"},
	{"files.refresh", "Refresh the files", "workspace", "Mod+R"},
	{"files.collapse", "Collapse all folders", "workspace", "Mod+Shift+C"},
	{"files.reveal", "Show in the file manager", "workspace", "Mod+Alt+R"},
	{"files.copyPath", "Copy the path", "workspace", "Mod+Alt+C"},
	{"files.copyRelPath", "Copy the relative path", "workspace", "Mod+Alt+Shift+C"},

	{"editor.run", "Run the statement at the cursor", "editor", "Mod+Enter"},
	{"editor.runAll", "Run all statements", "editor", "Mod+Shift+Enter"},
	{"editor.stop", "Stop the running statement", "editor", "Mod+."},
	{"editor.format", "Format SQL", "editor", "Mod+L"},
	{"editor.caseConvert", "Change the case of the selection", "editor", "Mod+Shift+U"},
	{"editor.save", "Save the query", "editor", "Mod+S"},
	{"editor.saveFile", "Save to a file", "editor", "Mod+Shift+S"},
	{"editor.paramHints", "Show parameter hints", "editor", "Mod+P"},
	{"editor.settings", "Open the editor settings", "editor", "Mod+Shift+,"},

	{"results.search", "Search the result", "results", "Mod+F"},
	{"results.submit", "Submit the changes", "results", "Mod+S"},
	{"results.refresh", "Refresh the result", "results", "Mod+R"},
	{"results.copy", "Copy the selected cells", "results", "Mod+C"},
	{"results.selectAll", "Select all cells", "results", "Mod+A"},
}

const shortcutPrefix = "shortcut."

func shortcutKey(name string) (Key, bool) {
	id, ok := strings.CutPrefix(name, shortcutPrefix)
	if !ok {
		return Key{}, false
	}
	for _, r := range Shortcuts {
		if r.ID == id {
			return Key{Name: name, Kind: Shortcut, Default: r.Default, Group: r.Scope, Title: r.Title,
				Description: "Keyboard shortcut: " + r.Title + ". Empty means none."}, true
		}
	}
	return Key{}, false
}

// ShortcutEntry is a shortcut with the binding in force.
type ShortcutEntry struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Scope   string `json:"scope"`
	Default string `json:"default"`
	Binding string `json:"binding"` // "" means no shortcut
	Custom  bool   `json:"custom"`  // the user changed it
}

func scopesOverlap(a, b string) bool { return a == b || a == "global" || b == "global" }

// shortcutOwner returns the title of another command that already uses binding in an overlapping scope.
func (s *Service) shortcutOwner(ctx context.Context, k Key, binding string) (string, error) {
	list, err := s.ListShortcuts(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range list {
		if shortcutPrefix+e.ID != k.Name && e.Binding == binding && scopesOverlap(e.Scope, k.Group) {
			return e.Title, nil
		}
	}
	return "", nil
}

// ListShortcuts returns every shortcut with its current binding, in table order.
func (s *Service) ListShortcuts(ctx context.Context) ([]ShortcutEntry, error) {
	out := make([]ShortcutEntry, 0, len(Shortcuts))
	for _, r := range Shortcuts {
		e, err := s.Get(ctx, shortcutPrefix+r.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, ShortcutEntry{ID: r.ID, Title: r.Title, Scope: r.Scope, Default: r.Default, Binding: e.Value, Custom: e.Source == "stored"})
	}
	return out, nil
}

// SetShortcut binds a command. A binding another command already has (in an overlapping scope) is CONFLICT
// unless force is set; then that command loses its binding and its id is returned in unbound. An empty
// binding unassigns the command.
func (s *Service) SetShortcut(ctx context.Context, id, binding string, force bool) (entry ShortcutEntry, unbound []string, err error) {
	k, ok := shortcutKey(shortcutPrefix + id)
	if !ok {
		return ShortcutEntry{}, nil, errs.Newf(errs.NotFound, "There is no shortcut %q.", id).WithHint("List them with `dbview settings get shortcut.<id>` or Settings.ListShortcuts.")
	}
	v, err := normalize(k, binding)
	if err != nil {
		return ShortcutEntry{}, nil, err
	}
	if v != "" && force {
		list, err := s.ListShortcuts(ctx)
		if err != nil {
			return ShortcutEntry{}, nil, err
		}
		for _, e := range list {
			if e.ID != id && e.Binding == v && scopesOverlap(e.Scope, k.Group) {
				if _, err := s.Set(ctx, shortcutPrefix+e.ID, ""); err != nil {
					return ShortcutEntry{}, nil, err
				}
				unbound = append(unbound, e.ID)
			}
		}
	}
	if _, err := s.Set(ctx, shortcutPrefix+id, v); err != nil {
		return ShortcutEntry{}, nil, err
	}
	list, err := s.ListShortcuts(ctx)
	if err != nil {
		return ShortcutEntry{}, nil, err
	}
	for _, e := range list {
		if e.ID == id {
			return e, unbound, nil
		}
	}
	return ShortcutEntry{}, nil, errs.New(errs.Internal, "The shortcut vanished.")
}

// ResetShortcuts puts one shortcut (id) or all of them (empty id) back to the defaults.
func (s *Service) ResetShortcuts(ctx context.Context, id string) error {
	for _, r := range Shortcuts {
		if id == "" || id == r.ID {
			if _, err := s.Unset(ctx, shortcutPrefix+r.ID); err != nil {
				return err
			}
		}
	}
	if id != "" {
		if _, ok := shortcutKey(shortcutPrefix + id); !ok {
			return errs.Newf(errs.NotFound, "There is no shortcut %q.", id)
		}
	}
	return nil
}

// ListEditor returns the editor options.
func (s *Service) ListEditor(ctx context.Context) ([]Entry, error) {
	out := make([]Entry, 0, len(editorKeys))
	for _, k := range editorKeys {
		e, err := s.Get(ctx, k.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// ResetEditor puts one editor option (name) or all of them (empty name) back to the defaults.
func (s *Service) ResetEditor(ctx context.Context, name string) error {
	found := name == ""
	for _, k := range editorKeys {
		if name == "" || name == k.Name {
			found = true
			if _, err := s.Unset(ctx, k.Name); err != nil {
				return err
			}
		}
	}
	if !found {
		return errs.Newf(errs.NotFound, "There is no editor setting %q.", name)
	}
	return nil
}

// modifier and key names accepted in a binding, with the canonical spelling.
var (
	modAlias = map[string]string{"mod": "Mod", "cmd": "Mod", "command": "Mod", "meta": "Mod", "ctrl": "Ctrl", "control": "Ctrl",
		"alt": "Alt", "option": "Alt", "opt": "Alt", "shift": "Shift"}
	modOrder  = []string{"Mod", "Ctrl", "Alt", "Shift"}
	namedKeys = map[string]string{"enter": "Enter", "return": "Enter", "tab": "Tab", "space": "Space", "escape": "Escape", "esc": "Escape",
		"backspace": "Backspace", "delete": "Delete", "insert": "Insert", "home": "Home", "end": "End", "pageup": "PageUp",
		"pagedown": "PageDown", "arrowup": "ArrowUp", "arrowdown": "ArrowDown", "arrowleft": "ArrowLeft", "arrowright": "ArrowRight",
		"plus": "Plus"}
	fKey = regexp.MustCompile(`^[Ff]([1-9]|1[0-9]|2[0-4])$`)
)

const punctuation = ",.-=/" + "\\" + ";'[]`"

// bareKeys may be used without a modifier: they do not type a character.
func bareOK(key string) bool {
	switch key {
	case "Enter", "Backspace", "Delete", "Escape":
		return true
	}
	return fKey.MatchString(key)
}

// CanonicalBinding checks a key binding and returns it in the one spelling the app stores:
// modifiers in the order Mod, Ctrl, Alt, Shift, then the key ("Mod+Shift+K", "F2"). Mod is Command on macOS
// and Control elsewhere. A letter, digit or symbol key needs Mod, Ctrl or Alt, so it cannot steal typing.
func CanonicalBinding(raw string) (string, error) {
	parts := strings.Split(strings.TrimSpace(raw), "+")
	if raw == "" || len(parts) == 0 {
		return "", errs.New(errs.InvalidArgument, "A shortcut needs a key.")
	}
	if strings.HasSuffix(strings.TrimSpace(raw), "++") { // "Mod++" is Mod and the plus key
		parts = append(parts[:len(parts)-2], "Plus")
	}
	keyPart := strings.TrimSpace(parts[len(parts)-1])
	mods := map[string]bool{}
	for _, p := range parts[:len(parts)-1] {
		m, ok := modAlias[strings.ToLower(strings.TrimSpace(p))]
		if !ok {
			return "", errs.Newf(errs.InvalidArgument, "%q is not a modifier; use Mod, Ctrl, Alt or Shift.", strings.TrimSpace(p))
		}
		if mods[m] {
			return "", errs.Newf(errs.InvalidArgument, "%s is given twice.", m)
		}
		mods[m] = true
	}
	var key string
	switch lower := strings.ToLower(keyPart); {
	case len([]rune(keyPart)) == 1 && strings.ContainsRune(punctuation, []rune(keyPart)[0]):
		key = keyPart
	case len(keyPart) == 1 && (lower[0] >= 'a' && lower[0] <= 'z' || lower[0] >= '0' && lower[0] <= '9'):
		key = strings.ToUpper(keyPart)
	case fKey.MatchString(keyPart):
		key = strings.ToUpper(keyPart)
	case namedKeys[lower] != "":
		key = namedKeys[lower]
	default:
		return "", errs.Newf(errs.InvalidArgument, "%q is not a key DBView can bind.", keyPart).
			WithHint("Use a letter, digit, F1 to F24, Enter, Backspace, Delete, Escape, Tab, Space, Home, End, PageUp, PageDown, an arrow key or one of " + punctuation + ".")
	}
	if !mods["Mod"] && !mods["Ctrl"] && !mods["Alt"] && !bareOK(key) {
		return "", errs.Newf(errs.InvalidArgument, "%s alone would steal typing; add Mod, Ctrl or Alt.", key)
	}
	var b strings.Builder
	for _, m := range modOrder {
		if mods[m] {
			b.WriteString(m + "+")
		}
	}
	b.WriteString(key)
	return b.String(), nil
}
