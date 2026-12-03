package app_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/task"
	"github.com/codecollab-co/dbview/internal/app/api"
)

func TestW4DriverCatalogue(t *testing.T) {
	a := start(t, "")
	var l api.ListDriversResponse
	a.must("DriverService.List", api.Empty{}, &l)
	states := map[string]string{}
	for _, e := range l.Items {
		states[e.ID] = string(e.State)
	}
	if len(l.Items) < 35 || states["postgres"] != "ready" || states["oracle"] != "driver_missing" || states["db2"] != "not_supported" {
		t.Fatalf("catalogue: %v", states)
	}
	a.wantCode("DriverService.Download", api.DriverRequest{ID: "oracle"}, errs.NeedsApproval)
	a.wantCode("DriverService.Download", api.DriverRequest{ID: "db2", Approved: true}, errs.NotSupported)
	a.wantCode("DriverService.Download", api.DriverRequest{ID: "postgres", Approved: true}, errs.InvalidArgument)

	jar := filepath.Join(t.TempDir(), "ojdbc-test.jar")
	f, _ := os.Create(jar) //nolint:gosec // a file in this test's own temporary folder
	w := zip.NewWriter(f)
	_, _ = w.Create("x.txt")
	_ = w.Close()
	_ = f.Close()
	a.wantCode("DriverService.Upload", api.UploadDriverRequest{ID: "oracle", Path: jar}, errs.NeedsApproval)
	var up struct{ Name string }
	a.must("DriverService.Upload", api.UploadDriverRequest{ID: "oracle", Path: jar, Approved: true}, &up)
	a.must("DriverService.List", api.Empty{}, &l)
	for _, e := range l.Items {
		if e.ID == "oracle" && e.State != "ready" {
			t.Fatalf("oracle after upload: %+v", e)
		}
	}
	// With a jar in place the download task ends without touching the network.
	var tk task.Task
	a.must("DriverService.Download", api.DriverRequest{ID: "oracle", Approved: true}, &tk)
	settle(t, a, tk.ID, task.Succeeded)
	var del api.DeleteDriverResponse
	a.wantCode("DriverService.Delete", api.DeleteDriverRequest{ID: "oracle"}, errs.NeedsApproval)
	a.must("DriverService.Delete", api.DeleteDriverRequest{ID: "oracle", Approved: true}, &del)
	if len(del.Removed) != 1 {
		t.Fatalf("removed: %v", del.Removed)
	}
}
