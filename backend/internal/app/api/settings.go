package api

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/settings"
	"github.com/codecollab-co/dbview/internal/app"
)

// SettingsService reads and changes the user's preferences.
type SettingsService struct{ a *app.App }

// Get returns the settings with defaults filled in.
func (s *SettingsService) Get(ctx context.Context, _ Empty) (SettingsView, error) {
	return do(ctx, s.a, "SettingsService.Get", func(ctx context.Context) (SettingsView, error) {
		v, err := s.a.GetSettings(ctx)
		return settingsView(v), err
	})
}

// SettingsView is the settings plus the page sizes the result toolbar offers (DefaultPageSize may be any size).
type SettingsView struct {
	app.Settings
	PageSizeOptions []int `json:"pageSizeOptions"`
}

func settingsView(v app.Settings) SettingsView {
	return SettingsView{Settings: v, PageSizeOptions: app.PageSizeOptions}
}

// UpdateSettingsRequest holds the fields to change.
type UpdateSettingsRequest struct {
	Patch app.SettingsPatch `json:"patch"`
}

// Update validates and stores a patch.
func (s *SettingsService) Update(ctx context.Context, req UpdateSettingsRequest) (SettingsView, error) {
	return do(ctx, s.a, "SettingsService.Update", func(ctx context.Context) (SettingsView, error) {
		v, err := s.a.UpdateSettings(ctx, req.Patch)
		return settingsView(v), err
	})
}

// ListShortcutsResponse lists every keyboard shortcut with its binding in force.
type ListShortcutsResponse struct {
	Items []settings.ShortcutEntry `json:"items"`
}

// ListShortcuts returns the 42 rebindable commands, defaults and changes. A binding is written like Mod+Shift+K
// (Mod is Command on macOS, Control elsewhere); an empty one means none.
func (s *SettingsService) ListShortcuts(ctx context.Context, _ Empty) (ListShortcutsResponse, error) {
	return do(ctx, s.a, "SettingsService.ListShortcuts", func(ctx context.Context) (ListShortcutsResponse, error) {
		list, err := s.a.Preferences().ListShortcuts(ctx)
		return ListShortcutsResponse{Items: nonNil(list)}, err
	})
}

// SetShortcutRequest binds a command. Force takes the binding away from a command that has it.
type SetShortcutRequest struct {
	ID      string `json:"id"`
	Binding string `json:"binding"`
	Force   bool   `json:"force,omitempty"`
}

// SetShortcutResponse is the changed shortcut and the commands that lost their binding to it.
type SetShortcutResponse struct {
	Shortcut settings.ShortcutEntry `json:"shortcut"`
	Unbound  []string               `json:"unbound"`
}

// SetShortcut changes a binding. A binding that another command in an overlapping scope has is CONFLICT
// (the message names it) unless Force is set.
func (s *SettingsService) SetShortcut(ctx context.Context, req SetShortcutRequest) (SetShortcutResponse, error) {
	return do(ctx, s.a, "SettingsService.SetShortcut", func(ctx context.Context) (SetShortcutResponse, error) {
		e, unbound, err := s.a.Preferences().SetShortcut(ctx, req.ID, req.Binding, req.Force)
		return SetShortcutResponse{Shortcut: e, Unbound: nonNil(unbound)}, err
	})
}

// ResetShortcutsRequest resets one shortcut, or all of them when ID is empty.
type ResetShortcutsRequest struct {
	ID string `json:"id,omitempty"`
}

// ResetShortcuts puts shortcuts back to their defaults and returns the list.
func (s *SettingsService) ResetShortcuts(ctx context.Context, req ResetShortcutsRequest) (ListShortcutsResponse, error) {
	return do(ctx, s.a, "SettingsService.ResetShortcuts", func(ctx context.Context) (ListShortcutsResponse, error) {
		p := s.a.Preferences()
		if err := p.ResetShortcuts(ctx, req.ID); err != nil {
			return ListShortcutsResponse{}, err
		}
		list, err := p.ListShortcuts(ctx)
		return ListShortcutsResponse{Items: nonNil(list)}, err
	})
}

// ListEditorSettingsResponse lists the editor options with their kind, choices and value.
type ListEditorSettingsResponse struct {
	Items []settings.Entry `json:"items"`
}

// ListEditorSettings returns the editor options (theme, font, line height, line numbers, minimap, word wrap,
// folding, line highlight, keyword case, completion, sticky scroll and the rest).
func (s *SettingsService) ListEditorSettings(ctx context.Context, _ Empty) (ListEditorSettingsResponse, error) {
	return do(ctx, s.a, "SettingsService.ListEditorSettings", func(ctx context.Context) (ListEditorSettingsResponse, error) {
		list, err := s.a.Preferences().ListEditor(ctx)
		return ListEditorSettingsResponse{Items: nonNil(list)}, err
	})
}

// SetEditorSettingRequest changes one editor option; the value is text (true, 14, upper...).
type SetEditorSettingRequest struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// SetEditorSetting validates and stores one editor option and returns the whole list.
func (s *SettingsService) SetEditorSetting(ctx context.Context, req SetEditorSettingRequest) (ListEditorSettingsResponse, error) {
	return do(ctx, s.a, "SettingsService.SetEditorSetting", func(ctx context.Context) (ListEditorSettingsResponse, error) {
		p := s.a.Preferences()
		if !strings.HasPrefix(req.Key, "editor.") {
			return ListEditorSettingsResponse{}, errs.New(errs.InvalidArgument, "This call changes editor options (keys start with editor.).").WithDetail("field: key")
		}
		if _, err := p.Set(ctx, req.Key, req.Value); err != nil {
			return ListEditorSettingsResponse{}, err
		}
		list, err := p.ListEditor(ctx)
		return ListEditorSettingsResponse{Items: nonNil(list)}, err
	})
}

// ResetEditorSettingsRequest resets one editor option, or all of them when Key is empty.
type ResetEditorSettingsRequest struct {
	Key string `json:"key,omitempty"`
}

// ResetEditorSettings puts editor options back to their defaults and returns the list.
func (s *SettingsService) ResetEditorSettings(ctx context.Context, req ResetEditorSettingsRequest) (ListEditorSettingsResponse, error) {
	return do(ctx, s.a, "SettingsService.ResetEditorSettings", func(ctx context.Context) (ListEditorSettingsResponse, error) {
		p := s.a.Preferences()
		if err := p.ResetEditor(ctx, req.Key); err != nil {
			return ListEditorSettingsResponse{}, err
		}
		list, err := p.ListEditor(ctx)
		return ListEditorSettingsResponse{Items: nonNil(list)}, err
	})
}
