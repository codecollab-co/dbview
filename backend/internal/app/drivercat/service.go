// Package drivercat is the catalogue of databases DBView lists, and the download, upload and removal of the JDBC driver jars
// of the ones it can open through the JDBC bridge.
package drivercat

import (
	"context"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

// KindDownload is the task kind of a driver download.
const KindDownload = "driver-download"

// State says whether a database can be opened now.
type State string

// The states of a catalogue entry.
const (
	Ready         State = "ready"          // a built-in database, or a JDBC driver that is installed
	DriverMissing State = "driver_missing" // DBView can open it once the jar is added
	NotSupported  State = "not_supported"  // DBView has no connection type for it
)

// Maven is where a driver jar is published.
type Maven struct {
	Group    string `json:"group"`
	Artifact string `json:"artifact"`
	Version  string `json:"version"`
	URL      string `json:"url"`
}

// Entry is one database of the catalogue.
type Entry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	DefaultPort int    `json:"defaultPort,omitempty"`
	// URLTemplate has {host}, {port} and {database}; jdbc: templates are the vendor's JDBC URL.
	URLTemplate string `json:"urlTemplate"`
	Kind        kind   `json:"kind"`
	// TypeID is the connection type to save a connection with; empty when State is not_supported.
	TypeID  string `json:"typeId,omitempty"`
	Maven   *Maven `json:"maven,omitempty"`
	License string `json:"license"`
	State   State  `json:"state"`
	// Reason explains the state in a sentence the UI can show.
	Reason string `json:"reason"`
	// CanDownload is true when DBView can fetch the jar itself (a pinned SHA-256 exists); CanUpload when a jar can be added.
	CanDownload bool              `json:"canDownload"`
	CanUpload   bool              `json:"canUpload"`
	Files       []jdbc.DriverFile `json:"files"`
}

// Service lists and changes drivers.
type Service struct {
	bridge *jdbc.Bridge
	tasks  *task.Engine
	specs  []jdbc.Spec
}

// New returns the service and registers the download task. specs are the JDBC types DBView can open (jdbc.Specs()).
func New(b *jdbc.Bridge, tasks *task.Engine, specs []jdbc.Spec) *Service {
	s := &Service{bridge: b, tasks: tasks, specs: specs}
	tasks.Register(KindDownload, task.RunnerFunc(s.runDownload))
	return s
}

func (s *Service) spec(id string) (jdbc.Spec, bool) {
	for _, sp := range s.specs {
		if sp.DriverID == id {
			return sp, true
		}
	}
	return jdbc.Spec{}, false
}

// List returns the whole catalogue and the folder the jars live in.
func (s *Service) List() (entries []Entry, folder string, err error) {
	infos, err := s.bridge.Drivers()
	if err != nil {
		return nil, "", err
	}
	for _, it := range catalogue {
		e := Entry{ID: it.id, Name: it.name, Category: it.category, DefaultPort: it.port, URLTemplate: it.url, Kind: it.kind,
			TypeID: it.typeID, License: it.license, Files: []jdbc.DriverFile{}}
		if m := parseMaven(it.maven); m != nil {
			e.Maven = m
		}
		switch {
		case it.kind != JDBC:
			e.State = Ready
			e.Reason = "Built in; no jar is needed."
			if it.kind == Compatible {
				e.Reason = "Speaks the " + it.typeID + " protocol, so DBView connects with the " + it.typeID + " type. DBView has not been tested against " + it.name + " itself."
			}
		default:
			sp, ok := s.spec(it.id)
			if !ok {
				e.State = NotSupported
				e.Reason = "DBView has no connection type for " + it.name + " yet: it has no SQL safety rules or metadata support for it, so even with the driver it cannot open a connection."
				break
			}
			e.TypeID, e.CanUpload = sp.Type.ID, true
			e.Maven, e.CanDownload = mavenOf(sp), sp.Source != nil
			if sp.Source == nil {
				e.Reason = "The vendor requires a login to download this driver; add the jar with upload."
			}
			for _, d := range infos {
				if d.ID == it.id {
					e.Files = nonNil(d.Files)
					if d.Installed {
						e.State, e.Reason = Ready, "The driver is installed."
					}
				}
			}
			if e.State != Ready {
				e.State = DriverMissing
				if e.Reason == "" {
					e.Reason = "The driver jar is not installed: download it or add your own."
				}
			}
		}
		entries = append(entries, e)
	}
	return entries, s.bridge.DriversDir(), nil
}

func nonNil(f []jdbc.DriverFile) []jdbc.DriverFile {
	if f == nil {
		return []jdbc.DriverFile{}
	}
	return f
}

func mavenOf(sp jdbc.Spec) *Maven {
	if sp.Source == nil {
		return nil
	}
	return &Maven{Group: sp.Source.Group, Artifact: sp.Source.Artifact, Version: sp.Source.Version, URL: sp.Source.URL()}
}

func parseMaven(s string) *Maven {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return nil
	}
	src := jdbc.Source{Group: parts[0], Artifact: parts[1], Version: parts[2]}
	return &Maven{Group: src.Group, Artifact: src.Artifact, Version: src.Version, URL: src.URL()}
}

// usable returns the spec of a driver DBView can open, or the error that says why not.
func (s *Service) usable(id string) (jdbc.Spec, error) {
	for _, it := range catalogue {
		if it.id != id {
			continue
		}
		if it.kind != JDBC {
			return jdbc.Spec{}, errs.Newf(errs.InvalidArgument, "%s is built in and has no driver jar.", it.name)
		}
		if sp, ok := s.spec(id); ok {
			return sp, nil
		}
		return jdbc.Spec{}, errs.Newf(errs.NotSupported, "DBView cannot open %s yet, so its driver is not downloaded or added.", it.name).
			WithHint("Only drivers of databases DBView can open are kept; see the list for each state.")
	}
	return jdbc.Spec{}, errs.Newf(errs.InvalidArgument, "There is no driver %q.", id)
}

func needsApproval(what string) error {
	return errs.New(errs.NeedsApproval, what+" needs your approval: a jar is code DBView loads.").
		WithNextAction("confirm").WithRisk("write").WithHint("Run it again with approved set.")
}

// DownloadSpec is a download task's description.
type DownloadSpec struct {
	DriverID string `json:"driverId"`
}

// DownloadResult is what a finished download task reports.
type DownloadResult struct {
	DriverID string            `json:"driverId"`
	Files    []jdbc.DriverFile `json:"files"`
	// AlreadyInstalled is true when a jar was there, so nothing was fetched.
	AlreadyInstalled bool `json:"alreadyInstalled,omitempty"`
}

// Download queues the download of a driver from Maven Central. The jar is checked against the SHA-256 pinned in DBView.
func (s *Service) Download(ctx context.Context, id string, approved bool) (task.Task, error) {
	sp, err := s.usable(id)
	if err != nil {
		return task.Task{}, err
	}
	if sp.Source == nil {
		return task.Task{}, errs.Newf(errs.NotSupported, "%s has no public download; add the vendor's jar with upload.", sp.Type.Name)
	}
	if !approved {
		return task.Task{}, needsApproval("Downloading the " + sp.Type.Name + " driver")
	}
	return s.tasks.Submit(ctx, task.NewTask{Kind: KindDownload, Title: "Download the " + sp.Type.Name + " driver", Spec: DownloadSpec{DriverID: id}})
}

func (s *Service) runDownload(ctx context.Context, h *task.Handle) error {
	var spec DownloadSpec
	if err := h.Spec(&spec); err != nil {
		return err
	}
	sp, err := s.usable(spec.DriverID)
	if err != nil {
		return err
	}
	before, _ := s.bridge.Drivers()
	res := DownloadResult{DriverID: spec.DriverID}
	for _, d := range before {
		if d.ID == spec.DriverID && d.Installed {
			res.AlreadyInstalled = true
		}
	}
	h.Logf("info", "Downloading %s", sp.Source.URL())
	if err := s.bridge.InstallDriverProgress(ctx, sp, func(done, total int64) {
		if total > 0 {
			h.SetTotals(nil, &total)
		}
		h.SetProgress(0, done)
	}); err != nil {
		return err
	}
	after, err := s.bridge.Drivers()
	if err != nil {
		return err
	}
	for _, d := range after {
		if d.ID == spec.DriverID {
			res.Files = nonNil(d.Files)
		}
	}
	h.SetResult(res)
	return nil
}

// Upload copies a jar the user has into the folder of a driver.
func (s *Service) Upload(id, path string, overwrite, approved bool) (jdbc.DriverFile, error) {
	sp, err := s.usable(id)
	if err != nil {
		return jdbc.DriverFile{}, err
	}
	if !approved {
		return jdbc.DriverFile{}, needsApproval("Adding " + path + " to the " + sp.Type.Name + " driver")
	}
	return s.bridge.UploadDriver(id, path, overwrite)
}

// Delete removes one jar of a driver, or all of them when jar is empty.
func (s *Service) Delete(id, jar string, approved bool) ([]string, error) {
	sp, err := s.usable(id)
	if err != nil {
		return nil, err
	}
	if !approved {
		return nil, needsApproval("Deleting the " + sp.Type.Name + " driver jars")
	}
	return s.bridge.DeleteDriver(id, jar)
}
