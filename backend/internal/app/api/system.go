package api

import (
	"context"
	"runtime"

	"github.com/codecollab-co/dbview/core/contract"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/buildinfo"
)

// SystemService reports build information and receives the UI's "I am up" signal.
type SystemService struct{ a *app.App }

// AppInfo describes this build.
type AppInfo struct {
	Version         string `json:"version"`
	Commit          string `json:"commit"`
	ContractVersion int    `json:"contractVersion"`
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	DataDir         string `json:"dataDir"`
}

// GetAppInfo returns build and contract information.
func (s *SystemService) GetAppInfo(ctx context.Context, _ Empty) (AppInfo, error) {
	return do(ctx, s.a, "SystemService.GetAppInfo", func(context.Context) (AppInfo, error) {
		b := buildinfo.Get()
		return AppInfo{Version: b.Version, Commit: b.Commit, ContractVersion: contract.Version,
			OS: runtime.GOOS, Arch: runtime.GOARCH, DataDir: s.a.Home}, nil
	})
}

// UIReadyRequest is sent by the UI after its first render.
type UIReadyRequest struct {
	UI   string `json:"ui"`
	Text string `json:"text,omitempty"`
}

const maxUITextLog = 2000

// UIReady writes the UI's first-render report to the log; it is how the window check proves the page ran.
func (s *SystemService) UIReady(ctx context.Context, req UIReadyRequest) (Empty, error) {
	return do(ctx, s.a, "SystemService.UIReady", func(context.Context) (Empty, error) {
		text := req.Text
		if len(text) > maxUITextLog {
			text = text[:maxUITextLog]
		}
		s.a.Log.Info("ui ready", "ui", req.UI, "text", text)
		return Empty{}, nil
	})
}
