//go:build desktop

// Command dbview-app is the DBView desktop application.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/api"
	"github.com/codecollab-co/dbview/internal/buildinfo"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "dbview-app:", err)
		os.Exit(1)
	}
}

func run() error {
	home, err := app.Home()
	if err != nil {
		return err
	}
	log, closeLog, err := openLog(home)
	if err != nil {
		return err
	}
	defer closeLog()
	sh := &shell{home: home, log: log}
	sh.initCrashLog()
	defer sh.recoverToCrashLog()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	core, err := app.OpenWith(ctx, app.Options{Home: home, Log: log})
	if err != nil {
		return err
	}
	sh.core = core
	core.StartHeartbeat(ctx)
	core.StartApprovalWatch(ctx)
	log.Info("started", "home", home)

	// The same service structs the end-to-end adapter dispatches; Wails binds their methods.
	svc := api.New(core)
	services := []application.Service{
		application.NewService(svc.System),
		application.NewService(svc.Connection),
		application.NewService(svc.Schema),
		application.NewService(svc.Query),
		application.NewService(svc.Workspace),
		application.NewService(svc.Settings),
		application.NewService(svc.AI),
		application.NewService(svc.Approval),
		application.NewService(svc.DataEdit),
		application.NewService(svc.Txn),
		application.NewService(svc.DDL),
		application.NewService(svc.Transfer),
		application.NewService(svc.Task),
		application.NewService(svc.TestData),
		application.NewService(svc.ER),
		application.NewService(svc.Diff),
		application.NewService(svc.Dashboard),
		application.NewService(svc.Driver),
	}

	var win *application.WebviewWindow
	wails := application.New(application.Options{
		Name:         "DBView",
		Description:  "Database client\nVersion " + buildinfo.Get().Version,
		ShouldQuit:   sh.shouldQuit,
		PanicHandler: sh.panicHandler,
		Services:     services,
		MarshalError: api.MarshalError,
		Assets:       application.AssetOptions{Handler: assetHandler(log)},
		Mac:          application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true, ActivationPolicy: activationPolicy()},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "app.dbview.desktop",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				log.Info("second instance refused; bringing the first window forward")
				if win != nil && !selfTest() {
					win.Restore()
					win.Focus()
				}
			},
		},
		OnShutdown: func() {
			log.Info("shutting down")
			if err := core.Close(); err != nil {
				log.Error("close", "err", err)
			}
		},
	})

	// Core events go to the window as typed Wails events of the same name.
	ch, cancel := core.Bus.Subscribe()
	defer cancel()
	go func() {
		first := true
		for ev := range ch {
			if first && ev.EventName() == app.EventHeartbeat {
				first = false
				log.Info("first heartbeat emitted to the window")
			}
			wails.Event.Emit(ev.EventName(), ev)
		}
	}()

	win = wails.Window.NewWithOptions(application.WebviewWindowOptions{Title: "DBView", Width: 1280, Height: 800, URL: "/", Hidden: selfTest() && os.Getenv("DBVIEW_SELFTEST") != "visible"})
	sh.wails, sh.win = wails, win
	sh.install()
	var runtimeReady atomic.Bool
	time.AfterFunc(8*time.Second, func() {
		if !runtimeReady.Load() {
			log.Warn("the page has not loaded the Wails runtime after 8 s: the UI bundle failed to start, or never imports @wailsio/runtime")
		}
	})
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		runtimeReady.Store(true)
		log.Info("window runtime ready")
		if os.Getenv("DBVIEW_SELFTEST") != "" {
			// After the page had time to render, report what it shows. The page posts to the asset handler.
			time.AfterFunc(4*time.Second, func() { win.ExecJS(selfTestJS) })
			time.AfterFunc(selfTestQuitAfter, func() { log.Info("selftest done; quitting"); wails.Quit() })
		}
	})
	go func() { // Ctrl-C or SIGTERM quit through Wails so OnShutdown runs; no question, a signal means stop now.
		<-ctx.Done()
		sh.confirmed.Store(true)
		wails.Quit()
	}()
	return wails.Run()
}
