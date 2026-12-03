package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/core/netproxy"
	"github.com/codecollab-co/dbview/driver/jdbc"
)

func (a *app) drivers() (*jdbc.Bridge, error) {
	if a.env.Drivers == nil {
		return nil, errs.New(errs.NotSupported, "This build of the CLI has no JDBC drivers.")
	}
	return a.env.Drivers, nil
}

func (a *app) driversCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "drivers",
		Short: "List, add and remove JDBC driver jars (SQL Server, Oracle)",
		Long: "SQL Server and Oracle run through JDBC drivers kept in <data folder>/drivers/<driver>/ (or DBVIEW_DRIVERS_DIR).\n" +
			"`download` fetches the driver from Maven Central and checks its pinned SHA-256; `upload` adds a jar you have, for\n" +
			"example the vendor's own. A jar is code that DBView loads: only add jars from a source you trust.",
	}
	cmd.AddCommand(a.driversListCmd(), a.driversDownloadCmd(), a.driversUploadCmd(), a.driversDeleteCmd())
	return cmd
}

type driversData struct {
	Folder  string            `json:"folder"`
	Drivers []jdbc.DriverInfo `json:"drivers"`
}

func (a *app) driversListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List the known drivers and the jars installed for each",
		Example: "  dbview drivers list --json",
		Args:    cobra.NoArgs,
		RunE: a.run(func(context.Context) (Result, error) {
			b, err := a.drivers()
			if err != nil {
				return Result{}, err
			}
			list, err := b.Drivers()
			if err != nil {
				return Result{}, err
			}
			rows := [][]string{{"DRIVER", "DATABASE", "STATE", "JARS", "SOURCE"}}
			for _, d := range list {
				state, source := "missing", "your own jar"
				if d.Installed {
					state = "installed"
				}
				if d.DownloadURL != "" {
					source = "download or upload"
				}
				var names []string
				for _, f := range d.Files {
					names = append(names, f.Name)
				}
				rows = append(rows, []string{d.ID, d.Database, state, strings.Join(names, ", "), source})
			}
			human := table(rows) + "\nfolder: " + b.DriversDir()
			for _, d := range list {
				if d.Legacy {
					human += "\nnote: " + d.ID + " is read from the old folder " + d.Folder + " because the folder above has none. `drivers upload` or `drivers download` puts a copy in the folder above."
				}
			}
			return Result{Data: driversData{Folder: b.DriversDir(), Drivers: list}, Human: human}, nil
		}),
	}
}

type driverChange struct {
	Driver  string   `json:"driver"`
	DryRun  bool     `json:"dryRun,omitempty"`
	Action  string   `json:"action"`
	Folder  string   `json:"folder"`
	Source  string   `json:"source,omitempty"`
	Files   []string `json:"files,omitempty"`
	Changed bool     `json:"changed"`
}

func (a *app) driversDownloadCmd() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "download <driver>",
		Short: "Download a driver from Maven Central (checked against a pinned SHA-256)",
		Long: "Download the driver jar into the drivers folder. The download is refused and discarded if its SHA-256 differs from\n" +
			"the one pinned in DBView. Does nothing when a jar is already installed. Oracle and SQL Server publish their drivers\n" +
			"on Maven Central; a driver with no public source must be added with `drivers upload`.",
		Example: "  dbview drivers download mssql\n  dbview drivers download oracle --dry-run",
		Args:    cobra.ExactArgs(1),
		RunE: a.runArgs(func(ctx context.Context, args []string) (Result, error) {
			b, err := a.drivers()
			if err != nil {
				return Result{}, err
			}
			spec, err := b.Spec(args[0])
			if err != nil {
				return Result{}, err
			}
			if !dryRun && a.env.Open != nil { // the download follows the proxy settings
				s, err := a.svc(ctx)
				if err != nil {
					return Result{}, err
				}
				if s.Proxy != nil {
					b.SetHTTPClient(netproxy.NewClient(s.Proxy.Source))
				}
			}
			d := driverChange{Driver: spec.DriverID, DryRun: dryRun, Action: "download", Folder: b.DriversDir()}
			if spec.Source != nil {
				d.Source = spec.Source.URL()
			}
			before, err := b.Drivers()
			if err != nil {
				return Result{}, err
			}
			installed := len(driverByID(before, spec.DriverID).Files) > 0
			if dryRun || installed {
				d.Changed = false
				human := "dry run: would download " + d.Source
				if installed {
					human = spec.DriverID + " already has a jar installed; nothing to download."
				}
				return Result{Data: d, Human: human}, nil
			}
			if err := b.InstallDriver(ctx, spec); err != nil {
				return Result{}, err
			}
			after, err := b.Drivers()
			if err != nil {
				return Result{}, err
			}
			for _, f := range driverByID(after, spec.DriverID).Files {
				d.Files = append(d.Files, f.Name)
			}
			d.Changed = true
			return Result{Data: d, Human: "Downloaded " + strings.Join(d.Files, ", ") + " into " + driverByID(after, spec.DriverID).Folder}, nil
		}),
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show where the driver would come from and download nothing")
	return cmd
}

func driverByID(list []jdbc.DriverInfo, id string) jdbc.DriverInfo {
	for _, d := range list {
		if d.ID == id {
			return d
		}
	}
	return jdbc.DriverInfo{}
}

func (a *app) driversUploadCmd() *cobra.Command {
	var yes, dryRun, force bool
	cmd := &cobra.Command{
		Use:   "upload <driver> <jar-file>",
		Short: "Add a driver jar you have to the drivers folder",
		Long: "Copy a JDBC driver jar into the folder of a driver. The file must be a jar (a zip archive) up to 256 MiB.\n" +
			"A jar is code that DBView loads when it opens a connection, so this needs --yes: only add jars from the vendor.",
		Example: "  dbview drivers upload oracle ~/Downloads/ojdbc17.jar --yes\n  dbview drivers upload mssql ./mssql-jdbc.jar --dry-run",
		Args:    cobra.ExactArgs(2),
		RunE: a.runArgs(func(_ context.Context, args []string) (Result, error) {
			b, err := a.drivers()
			if err != nil {
				return Result{}, err
			}
			spec, err := b.Spec(args[0])
			if err != nil {
				return Result{}, err
			}
			d := driverChange{Driver: spec.DriverID, DryRun: dryRun, Action: "upload", Folder: b.DriversDir(), Source: args[1]}
			if dryRun {
				return Result{Data: d, Human: fmt.Sprintf("dry run: would copy %s into %s/%s (needs --yes).", args[1], b.DriversDir(), spec.DriverID)}, nil
			}
			if !yes {
				return Result{}, needsYes("Adding "+args[1]+" to the "+spec.DriverID+" driver (a jar is code DBView will load)", "add it")
			}
			f, err := b.UploadDriver(spec.DriverID, args[1], force)
			if err != nil {
				return Result{}, err
			}
			d.Files, d.Changed = []string{f.Name}, true
			return Result{Data: d, Human: fmt.Sprintf("Added %s (%s bytes, sha256 %s) to %s.", f.Name, strconv.FormatInt(f.Size, 10), f.SHA256, spec.DriverID)}, nil
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm that you trust this jar")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be copied and copy nothing")
	cmd.Flags().BoolVar(&force, "force", false, "replace a jar of the same name")
	return cmd
}

func (a *app) driversDeleteCmd() *cobra.Command {
	var yes, dryRun bool
	cmd := &cobra.Command{
		Use:     "delete <driver> [jar-name]",
		Short:   "Delete the jars of a driver, or one jar",
		Example: "  dbview drivers delete oracle --yes\n  dbview drivers delete mssql mssql-jdbc-13.6.3.jre11.jar --yes",
		Args:    cobra.RangeArgs(1, 2),
		RunE: a.runArgs(func(_ context.Context, args []string) (Result, error) {
			b, err := a.drivers()
			if err != nil {
				return Result{}, err
			}
			spec, err := b.Spec(args[0])
			if err != nil {
				return Result{}, err
			}
			jar := ""
			if len(args) == 2 {
				jar = args[1]
			}
			d := driverChange{Driver: spec.DriverID, DryRun: dryRun, Action: "delete", Folder: b.DriversDir()}
			if dryRun {
				list, err := b.Drivers()
				if err != nil {
					return Result{}, err
				}
				for _, f := range driverByID(list, spec.DriverID).Files {
					if jar == "" || f.Name == jar {
						d.Files = append(d.Files, f.Name)
					}
				}
				if len(d.Files) == 0 {
					return Result{}, errs.Newf(errs.NotFound, "%s has no matching jar to delete.", spec.DriverID).WithHint("Run `dbview drivers list`.")
				}
				return Result{Data: d, Human: "dry run: would delete " + strings.Join(d.Files, ", ")}, nil
			}
			if !yes {
				return Result{}, needsYes("Deleting the "+spec.DriverID+" driver jars", "delete them")
			}
			gone, err := b.DeleteDriver(spec.DriverID, jar)
			if err != nil {
				return Result{}, err
			}
			d.Files, d.Changed = gone, true
			return Result{Data: d, Human: "Deleted " + strings.Join(gone, ", ")}, nil
		}),
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm the delete")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be deleted and delete nothing")
	return cmd
}

func init() { registerGroup((*app).driversCmd) }
