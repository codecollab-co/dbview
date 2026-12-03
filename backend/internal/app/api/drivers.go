package api

import (
	"context"

	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/driver/jdbc"
	"github.com/codecollab-co/dbview/internal/app"
	"github.com/codecollab-co/dbview/internal/app/drivercat"
)

// DriverService lists the databases DBView knows (built in, wire-compatible, or through a JDBC driver) with the state of
// each, and downloads, adds and removes the JDBC driver jars of the ones it can open. A jar is code DBView loads, so
// every change needs `approved: true`.
type DriverService struct{ a *app.App }

// ListDriversResponse is the catalogue.
type ListDriversResponse struct {
	// Folder is where the jars live.
	Folder string            `json:"folder"`
	Items  []drivercat.Entry `json:"items"`
}

// List returns every database of the catalogue: state ready, driver_missing or not_supported, with the connection URL
// template, the Maven coordinates and the licence note.
func (s *DriverService) List(ctx context.Context, _ Empty) (ListDriversResponse, error) {
	return do(ctx, s.a, "DriverService.List", func(context.Context) (ListDriversResponse, error) {
		items, folder, err := s.a.Drivers.List()
		return ListDriversResponse{Folder: folder, Items: nonNil(items)}, err
	})
}

// DriverRequest names a driver and says the user approved the change.
type DriverRequest struct {
	ID       string `json:"id"`
	Approved bool   `json:"approved,omitempty"`
}

// Download queues a task (kind driver-download) that fetches the jar from Maven Central and checks its SHA-256.
func (s *DriverService) Download(ctx context.Context, req DriverRequest) (task.Task, error) {
	return do(ctx, s.a, "DriverService.Download", func(ctx context.Context) (task.Task, error) {
		return s.a.Drivers.Download(ctx, req.ID, req.Approved)
	})
}

// UploadDriverRequest adds a jar from a file the user chose.
type UploadDriverRequest struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Overwrite bool   `json:"overwrite,omitempty"`
	Approved  bool   `json:"approved,omitempty"`
}

// Upload copies a local jar into the driver's folder after checking that it is a jar of a sane name and size.
func (s *DriverService) Upload(ctx context.Context, req UploadDriverRequest) (jdbc.DriverFile, error) {
	return do(ctx, s.a, "DriverService.Upload", func(context.Context) (jdbc.DriverFile, error) {
		return s.a.Drivers.Upload(req.ID, req.Path, req.Overwrite, req.Approved)
	})
}

// DeleteDriverRequest removes one jar, or every jar when Jar is empty.
type DeleteDriverRequest struct {
	ID       string `json:"id"`
	Jar      string `json:"jar,omitempty"`
	Approved bool   `json:"approved,omitempty"`
}

// DeleteDriverResponse lists the jars removed.
type DeleteDriverResponse struct {
	Removed []string `json:"removed"`
}

// Delete removes jars from the drivers folder.
func (s *DriverService) Delete(ctx context.Context, req DeleteDriverRequest) (DeleteDriverResponse, error) {
	return do(ctx, s.a, "DriverService.Delete", func(context.Context) (DeleteDriverResponse, error) {
		gone, err := s.a.Drivers.Delete(req.ID, req.Jar, req.Approved)
		return DeleteDriverResponse{Removed: nonNil(gone)}, err
	})
}
