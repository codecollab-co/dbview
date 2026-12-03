package jdbc

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// Specs are the database types reached through JDBC drivers that DBView knows.
func Specs() []Spec { return []Spec{SQLServer, Oracle} }

// MaxJarBytes is the largest driver jar an upload accepts.
const MaxJarBytes = 256 << 20

var jarName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,120}\.jar$`)

// DriverFile is one jar in a driver's folder.
type DriverFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// DriverInfo is one known JDBC driver and what is installed for it.
type DriverInfo struct {
	ID        string `json:"id"`
	Database  string `json:"database"`
	Installed bool   `json:"installed"`
	Folder    string `json:"folder"`
	// Legacy is true when the jars come from the old ~/.dbview/drivers folder because the data folder has none.
	Legacy bool         `json:"legacy,omitempty"`
	Files  []DriverFile `json:"files"`
	// DownloadURL is where DownloadDriver fetches the jar from; empty when the vendor requires a login.
	DownloadURL string `json:"downloadUrl,omitempty"`
}

// DriversDir is the folder with one subfolder of jars per driver.
func (b *Bridge) DriversDir() string { return b.driversDir() }

// Drivers lists the known drivers and the jars each has.
func (b *Bridge) Drivers() ([]DriverInfo, error) {
	var out []DriverInfo
	for _, s := range Specs() {
		dir, legacy := b.jarDir(s.DriverID)
		files, err := driverFilesIn(dir)
		if err != nil {
			return nil, err
		}
		info := DriverInfo{ID: s.DriverID, Database: s.Type.Name, Installed: len(files) > 0, Folder: dir, Legacy: legacy, Files: files}
		if s.Source != nil {
			info.DownloadURL = s.Source.URL()
		}
		out = append(out, info)
	}
	return out, nil
}

// Spec returns the known driver with this id.
func (b *Bridge) Spec(id string) (Spec, error) {
	var ids []string
	for _, s := range Specs() {
		if s.DriverID == id {
			return s, nil
		}
		ids = append(ids, s.DriverID)
	}
	return Spec{}, errs.Newf(errs.InvalidArgument, "There is no driver %q.", id).WithHint("The drivers are: " + strings.Join(ids, ", ") + ".")
}

func (b *Bridge) driverFiles(id string) ([]DriverFile, error) {
	return driverFilesIn(filepath.Join(b.driversDir(), id))
}

func driverFilesIn(dir string) ([]DriverFile, error) {
	jars, _ := filepath.Glob(filepath.Join(dir, "*.jar"))
	sort.Strings(jars)
	files := []DriverFile{}
	for _, j := range jars {
		sum, size, err := hashFile(j)
		if err != nil {
			return nil, errs.Wrap(errs.Internal, "A driver jar cannot be read.", err).WithDetail(j)
		}
		files = append(files, DriverFile{Name: filepath.Base(j), Size: size, SHA256: sum})
	}
	return files, nil
}

func hashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(path) //nolint:gosec // inside the drivers folder or a path the user named
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	size, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}

// UploadDriver copies the jar at src into the folder of driver id. The file must be a jar (a zip archive)
// of a sane name and size; it never replaces a jar of the same name unless overwrite is true.
// A jar is code the bridge loads, so callers should ask the user before they call this.
func (b *Bridge) UploadDriver(id, src string, overwrite bool) (DriverFile, error) {
	if _, err := b.Spec(id); err != nil {
		return DriverFile{}, err
	}
	name := filepath.Base(src)
	if !jarName.MatchString(name) {
		return DriverFile{}, errs.Newf(errs.InvalidArgument, "%q is not a usable jar name.", name).
			WithHint("Use a file named like ojdbc17-23.26.jar (letters, digits, . _ + -).")
	}
	in, err := os.Open(src) //nolint:gosec // the path the user gave
	if err != nil {
		return DriverFile{}, errs.Wrap(errs.NotFound, "The jar file cannot be opened.", err).WithDetail(src)
	}
	defer func() { _ = in.Close() }()
	fi, err := in.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return DriverFile{}, errs.New(errs.InvalidArgument, "The driver must be a regular file.").WithDetail(src)
	}
	if fi.Size() > MaxJarBytes {
		return DriverFile{}, errs.Newf(errs.InvalidArgument, "The jar is larger than %d MiB.", MaxJarBytes>>20).WithDetail(src)
	}
	magic := make([]byte, 4)
	if _, err := io.ReadFull(in, magic); err != nil || string(magic) != "PK\x03\x04" {
		return DriverFile{}, errs.New(errs.InvalidArgument, "The file is not a jar (a zip archive).").WithDetail(src)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return DriverFile{}, errs.From(err)
	}
	dir := filepath.Join(b.driversDir(), id)
	final := filepath.Join(dir, name)
	if _, err := os.Stat(final); err == nil && !overwrite {
		return DriverFile{}, errs.Newf(errs.Conflict, "%s already holds %s.", id, name).WithHint("Use --force to replace it, or delete it first.")
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return DriverFile{}, errs.Wrap(errs.Internal, "The drivers folder cannot be created.", err).WithDetail(dir)
	}
	tmp, err := os.CreateTemp(dir, "upload-*.part")
	if err != nil {
		return DriverFile{}, errs.Wrap(errs.Internal, "The driver cannot be saved.", err).WithDetail(dir)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), in); err != nil {
		_ = tmp.Close()
		return DriverFile{}, errs.Wrap(errs.Internal, "The driver cannot be copied.", err)
	}
	if err := tmp.Close(); err != nil {
		return DriverFile{}, errs.From(err)
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return DriverFile{}, errs.Wrap(errs.Internal, "The driver cannot be saved.", err).WithDetail(final)
	}
	return DriverFile{Name: name, Size: fi.Size(), SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// DeleteDriver removes one jar of driver id, or every jar when jar is empty, and returns the names removed.
func (b *Bridge) DeleteDriver(id, jar string) ([]string, error) {
	if _, err := b.Spec(id); err != nil {
		return nil, err
	}
	files, err := b.driverFiles(id)
	if err != nil {
		return nil, err
	}
	var gone []string
	for _, f := range files {
		if jar != "" && f.Name != jar {
			continue
		}
		if err := os.Remove(filepath.Join(b.driversDir(), id, f.Name)); err != nil {
			return gone, errs.Wrap(errs.Internal, "A driver jar cannot be deleted.", err).WithDetail(f.Name)
		}
		gone = append(gone, f.Name)
	}
	if len(gone) == 0 {
		if jar != "" {
			return nil, errs.Newf(errs.NotFound, "%s has no jar named %s.", id, jar).WithHint("Run `dbview drivers list`.")
		}
		e := errs.Newf(errs.NotFound, "No jar of %s is installed in %s.", id, b.driversDir())
		if dir, legacy := b.jarDir(id); legacy {
			e = e.WithHint("The jars DBView uses are in the old folder " + dir + ". It is never changed from here; delete them there by hand.")
		}
		return nil, e
	}
	_ = os.Remove(filepath.Join(b.driversDir(), id)) // only succeeds when empty
	return gone, nil
}
