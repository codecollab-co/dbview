//go:build desktop

package main

import (
	"bytes"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/codecollab-co/dbview/internal/app"
)

const (
	selfTestPath  = "/__dbview/selftest" // the page posts what it shows
	selfTestProbe = "/__dbview/probe.js" // loaded first by index.html: reports errors from the very start
	selfTestErr   = "/__dbview/error"
	// selfTestQuitAfter is how long after the runtime is ready the self-test lets the scenario run before it quits.
	selfTestQuitAfter = 22 * time.Second
)

// probeJS is injected into index.html (self-test only) before any other script. It reports every uncaught
// error, unhandled rejection, console.error/warn, and CSP violation to the log, so a web view that lacks an
// API shows up as a line instead of a blank window. window.__dbviewSelfTest is what selfTestJS calls.
const probeJS = `(function () {
  var post = function (path, body) { try { fetch(path, {method: "POST", body: JSON.stringify(body)}) } catch (e) {} };
  var err = function (kind, msg, extra) { post("` + selfTestErr + `", {kind: kind, message: String(msg), extra: extra || ""}) };
  window.addEventListener("error", function (e) { err("error", e.message, e.filename + ":" + e.lineno + ":" + e.colno + " " + (e.error && e.error.stack || "")) });
  window.addEventListener("unhandledrejection", function (e) { err("unhandledrejection", e.reason && (e.reason.message || e.reason), e.reason && e.reason.stack || "") });
  document.addEventListener("securitypolicyviolation", function (e) { err("csp", e.violatedDirective + " blocked " + e.blockedURI, e.sourceFile + ":" + e.lineNumber) });
  ["error", "warn"].forEach(function (level) {
    var orig = console[level];
    console[level] = function () { err("console." + level, Array.prototype.slice.call(arguments).map(String).join(" ")); return orig.apply(console, arguments) };
  });
  var shot = function (step) {
    var q = function (s) { return document.querySelectorAll(s).length };
    post("` + selfTestPath + `", {step: step, title: document.title, url: location.href, size: [innerWidth, innerHeight], theme: document.documentElement.dataset.theme || "",
      hasRoot: !!document.getElementById("root"), elements: q("*"), buttons: q("button"), dialogs: q('[role="dialog"]'), monaco: q(".monaco-editor"),
      canvas: q("canvas"), text: document.body.innerText.slice(0, 1200)});
  };
  var mac = /Mac/.test(navigator.platform); // the app's shortcut modifier is Cmd on macOS and Ctrl elsewhere
  var press = function (key, shift) { window.dispatchEvent(new KeyboardEvent("keydown", {key: key, metaKey: mac, ctrlKey: !mac, shiftKey: !!shift, bubbles: true})) };
  var wait = function (ms) { return new Promise(function (r) { setTimeout(r, ms) }) };
  // The scenario: what a person would see at start, then the settings dialog, the palette, and a new console (Monaco and its worker).
  window.__dbviewSelfTest = async function () {
    shot("start");
    var has = {requestIdleCallback: "requestIdleCallback" in window, structuredClone: "structuredClone" in window, ResizeObserver: "ResizeObserver" in window,
      IntersectionObserver: "IntersectionObserver" in window, OffscreenCanvas: "OffscreenCanvas" in window, Worker: "Worker" in window, AbortController: "AbortController" in window,
      BigInt: "BigInt" in window, randomUUID: !!(window.crypto && window.crypto.randomUUID), clipboard: !!navigator.clipboard, arrayAt: !!Array.prototype.at, hasOwn: !!Object.hasOwn};
    var missing = Object.keys(has).filter(function (k) { return !has[k] });
    post("` + selfTestPath + `", {step: "apis", missing: missing, platform: navigator.platform, ua: navigator.userAgent});
    press(","); await wait(1200);
    for (var i = 0; i < 8 && document.body.innerText.indexOf("Shortcuts") < 0; i++) await wait(300); // a slow machine loads the settings chunk late
    await wait(600); shot("settings");
    document.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true})); window.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true})); await wait(600);
    press("k"); await wait(1200); shot("palette");
    window.dispatchEvent(new KeyboardEvent("keydown", {key: "Escape", bubbles: true})); await wait(600);
    press("t"); await wait(4000); shot("console");
    // Type into the editor (Monaco creates its worker on the first edit) and check that a blob worker can start under the page's CSP.
    var ta = document.querySelector(".monaco-editor textarea");
    var execOK = null, active = false, how = "execCommand";
    if (ta) { ta.focus(); active = document.activeElement === ta; execOK = document.execCommand("insertText", false, "select 1 as one"); }
    await wait(1500);
    var shown = function () { return (document.querySelector(".monaco-editor .view-lines") || {}).innerText || "" };
    if (ta && shown().indexOf("select") < 0) { // the web view refused the command (window not key?): feed the textarea the way a keyboard would
      how = "input event"; ta.value = "select 1 as one"; ta.dispatchEvent(new InputEvent("input", {data: "select 1 as one", inputType: "insertText", bubbles: true}));
    }
    await wait(1500);
    post("` + selfTestPath + `", {step: "typed", how: how, execOK: execOK, active: active, hasFocus: document.hasFocus(), editorText: shown(), focused: !!ta});
    var blobOK = await new Promise(function (resolve) {
      try { var w = new Worker(URL.createObjectURL(new Blob(["postMessage(1)"], {type: "text/javascript"}))); w.onmessage = function () { resolve("ok") }; w.onerror = function (e) { resolve("error " + e.message) }; setTimeout(function () { resolve("timeout") }, 3000) } catch (e) { resolve("throw " + e) }
    });
    post("` + selfTestPath + `", {step: "blob-worker", result: blobOK});
  };
})();`

// selfTestJS starts the scenario in the page.
const selfTestJS = `window.__dbviewSelfTest && window.__dbviewSelfTest()`

// selfTest reports whether DBVIEW_SELFTEST is set. The self-test never shows a window and never takes focus or a Dock icon,
// so it can run on a machine somebody is working on.
// DBVIEW_SELFTEST=visible keeps the window shown: WebKitGTK gives a hidden window a 0x0 page, so the Linux CI run (an invisible
// Xvfb screen) needs it to see the settings dialog.
func selfTest() bool { return os.Getenv("DBVIEW_SELFTEST") != "" }

func activationPolicy() application.ActivationPolicy {
	if selfTest() {
		return application.ActivationPolicyAccessory
	}
	return application.ActivationPolicyRegular
}

// withCSP sets the app's Content-Security-Policy on every response.
func withCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", app.ContentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// assetHandler serves the embedded frontend; with DBVIEW_SELFTEST=1 it also injects the probe into index.html
// and accepts the reports.
func assetHandler(log *slog.Logger) http.Handler {
	files := withCSP(http.FileServerFS(webAssets()))
	if !selfTest() {
		return files
	}
	index, indexErr := fs.ReadFile(webAssets(), "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == selfTestPath && r.Method == http.MethodPost:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
			log.Info("selftest report", "page", string(body))
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == selfTestErr && r.Method == http.MethodPost:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 16<<10))
			log.Warn("selftest page error", "page", string(body))
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == selfTestProbe:
			w.Header().Set("Content-Type", "text/javascript")
			w.Header().Set("Content-Security-Policy", app.ContentSecurityPolicy)
			_, _ = io.WriteString(w, probeJS)
		case (r.URL.Path == "/" || r.URL.Path == "/index.html") && indexErr == nil:
			log.Info("selftest asset", "path", r.URL.Path+" (probe injected)")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", app.ContentSecurityPolicy)
			_, _ = w.Write(bytes.Replace(index, []byte("<head>"), []byte(`<head><script src="`+selfTestProbe+`"></script>`), 1))
		default:
			log.Info("selftest asset", "path", r.URL.Path) // shows which files the page asked for
			files.ServeHTTP(w, r)
		}
	})
}
