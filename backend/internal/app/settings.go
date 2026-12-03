package app

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
)

const settingsKey = "ui.settings"

// Settings are the user's app-wide preferences.
type Settings struct {
	Theme           string `json:"theme"` // system, light or dark
	EditorFontSize  int    `json:"editorFontSize"`
	DefaultPageSize int    `json:"defaultPageSize"`
}

// PageSizeOptions are the page sizes of the result toolbar.
var PageSizeOptions = []int{50, 100, 200, 500, 1000, 2000, 5000}

// Preferences returns the settings service over the app database: editor options, shortcuts and the query defaults.
func (a *App) Preferences() *settings.Service { return settings.New(a.Settings, time.Now) }

// SettingsPatch changes the fields that are set.
type SettingsPatch struct {
	Theme           *string `json:"theme,omitempty"`
	EditorFontSize  *int    `json:"editorFontSize,omitempty"`
	DefaultPageSize *int    `json:"defaultPageSize,omitempty"`
}

// DefaultSettings returns the settings of a fresh install.
func DefaultSettings() Settings {
	return Settings{Theme: "system", EditorFontSize: 13, DefaultPageSize: defaultPage}
}

// GetSettings returns the stored settings with defaults filled in.
func (a *App) GetSettings(ctx context.Context) (Settings, error) {
	s := DefaultSettings()
	raw, err := a.Settings.Get(ctx, settingsKey)
	if errs.CodeOf(err) == errs.NotFound {
		return a.withEditorFont(ctx, s)
	}
	if err != nil {
		return Settings{}, err
	}
	if err := json.Unmarshal([]byte(raw), &s); err != nil { // fields missing in an older document keep their default
		return Settings{}, errs.Wrap(errs.Internal, "The saved settings are damaged.", err)
	}
	return a.withEditorFont(ctx, s)
}

// withEditorFont lets editor.fontSize (the one source for the editor font) win over the older copy in the document.
func (a *App) withEditorFont(ctx context.Context, s Settings) (Settings, error) {
	e, err := a.Preferences().Get(ctx, "editor.fontSize")
	if err != nil {
		return Settings{}, err
	}
	if e.Source == "stored" {
		if n, err := strconv.Atoi(e.Value); err == nil {
			s.EditorFontSize = n
		}
	}
	return s, nil
}

// UpdateSettings validates and stores a patch and returns the result.
func (a *App) UpdateSettings(ctx context.Context, p SettingsPatch) (Settings, error) {
	s, err := a.GetSettings(ctx)
	if err != nil {
		return Settings{}, err
	}
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	if p.Theme != nil {
		if t := *p.Theme; t != "system" && t != "light" && t != "dark" {
			return Settings{}, bad("theme", "The theme must be system, light or dark.")
		}
		s.Theme = *p.Theme
	}
	if p.EditorFontSize != nil {
		if n := *p.EditorFontSize; n < 8 || n > 40 {
			return Settings{}, bad("editorFontSize", "The font size must be between 8 and 40.")
		}
		if _, err := a.Preferences().Set(ctx, "editor.fontSize", strconv.Itoa(*p.EditorFontSize)); err != nil {
			return Settings{}, err
		}
		s.EditorFontSize = *p.EditorFontSize
	}
	if p.DefaultPageSize != nil {
		if n := *p.DefaultPageSize; n < 1 || n > maxPageRows {
			return Settings{}, bad("defaultPageSize", "The page size must be between 1 and 5000.")
		}
		s.DefaultPageSize = *p.DefaultPageSize
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return Settings{}, errs.Wrap(errs.Internal, "Could not encode the settings.", err)
	}
	if err := a.Settings.Set(ctx, settingsKey, string(raw), time.Now()); err != nil {
		return Settings{}, err
	}
	return a.withEditorFont(ctx, s)
}
