// Package buildinfo reports the version of the running binary.
// Release builds set the variables with -ldflags "-X github.com/codecollab-co/dbview/internal/buildinfo.Version=...".
package buildinfo

import "runtime/debug"

// Set at link time; the defaults apply to a plain `go build`.
var (
	Version = "2.1.0"
	Commit  = ""
	Date    = ""
)

// Info is what `dbview version` and the About screen show.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
}

// Get returns the build information, falling back to the VCS data Go embeds
// when the binary was built without ldflags.
func Get() Info {
	info := Info{Version: Version, Commit: Commit, Date: Date}
	if info.Commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if len(s.Value) > 12 {
						info.Commit = s.Value[:12]
					} else {
						info.Commit = s.Value
					}
				case "vcs.time":
					if info.Date == "" {
						info.Date = s.Value
					}
				}
			}
		}
	}
	return info
}
