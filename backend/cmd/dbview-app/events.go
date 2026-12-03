//go:build desktop

package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/codecollab-co/dbview/internal/app"
)

// One line per event of the contract. The binding generator reads these calls to write the
// typed event constants and payload types into frontend/src/bindings; events_test.go in
// tests/app checks that every name in internal/app/events.go is listed here.
func init() {
	application.RegisterEvent[app.ConnectionStateEvent](app.EventConnectionState)
	application.RegisterEvent[app.QueryStartedEvent](app.EventQueryStarted)
	application.RegisterEvent[app.QueryColumnsEvent](app.EventQueryColumns)
	application.RegisterEvent[app.QueryRowsEvent](app.EventQueryRows)
	application.RegisterEvent[app.QueryProgressEvent](app.EventQueryProgress)
	application.RegisterEvent[app.QueryDoneEvent](app.EventQueryDone)
	application.RegisterEvent[app.QueryFailedEvent](app.EventQueryFailed)
	application.RegisterEvent[app.HeartbeatEvent](app.EventHeartbeat)
	application.RegisterEvent[app.TunnelStateEvent](app.EventTunnelState)
	application.RegisterEvent[app.ApprovalWaitingEvent](app.EventApprovalWaiting)
	application.RegisterEvent[app.ApprovalResolvedEvent](app.EventApprovalResolved)
	application.RegisterEvent[app.AITokenEvent](app.EventAIToken)
	application.RegisterEvent[app.AIToolCallEvent](app.EventAIToolCall)
	application.RegisterEvent[app.AIPendingEvent](app.EventAIPending)
	application.RegisterEvent[app.AIDoneEvent](app.EventAIDone)
	application.RegisterEvent[app.AIFailedEvent](app.EventAIFailed)
	application.RegisterEvent[app.TxnStateEvent](app.EventTxnState)
	application.RegisterEvent[app.TxnRolledBackEvent](app.EventTxnRolledBack)
	application.RegisterEvent[app.DataEditProgressEvent](app.EventDataEditProgress)
	application.RegisterEvent[app.TaskStateEvent](app.EventTaskState)
	application.RegisterEvent[app.TaskProgressEvent](app.EventTaskProgress)
	application.RegisterEvent[app.TaskLogEvent](app.EventTaskLog)
}
