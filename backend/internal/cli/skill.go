package cli

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/codecollab-co/dbview/core/errs"
	"github.com/codecollab-co/dbview/internal/buildinfo"
)

// The skill bundle is a copy of skill/dbview/ at the repository root (go embed cannot reach outside
// the module). `go generate ./internal/cli` refreshes the copy; a test fails when it is stale.
//
//go:generate sh -c "rm -rf skillbundle && mkdir skillbundle && cp -R ../../../skill/dbview/. skillbundle/"
//go:embed skillbundle
var skillBundle embed.FS

const (
	skillDirName      = "dbview"
	skillManifestName = ".dbview-skill.json"
	skillManagedBy    = "dbview"
)

// skillManifest is written next to the files. Its presence is how DBView recognises a folder it created.
type skillManifest struct {
	ManagedBy    string            `json:"managedBy"`
	SkillVersion string            `json:"skillVersion"`
	CLIVersion   string            `json:"cliVersion"`
	InstalledAt  time.Time         `json:"installedAt"`
	Files        map[string]string `json:"files"` // relative path -> sha256
}

type skillClient struct {
	ID   string
	Name string
}

var skillClients = []skillClient{{"claude-code", "Claude Code"}, {"codex", "Codex"}}

// skillsDir is the folder a client reads skills from.
func (a *app) skillsDir(client string) (string, error) {
	switch client {
	case "claude-code":
		if a.env.UserHome != "" {
			return filepath.Join(a.env.UserHome, ".claude", "skills"), nil
		}
	case "codex":
		switch {
		case a.env.CodexHome != "":
			return filepath.Join(a.env.CodexHome, "skills"), nil
		case a.env.UserHome != "":
			return filepath.Join(a.env.UserHome, ".codex", "skills"), nil
		}
	default:
		return "", errs.Newf(errs.InvalidArgument, "Unknown client %q.", client).WithHint("Use claude-code or codex.")
	}
	return "", errs.New(errs.InvalidArgument, "Could not find your home folder.").WithHint("Give the skills folder with --dir.")
}

// bundleFiles returns the embedded files by relative path.
func bundleFiles() (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(skillBundle, "skillbundle", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := skillBundle.ReadFile(p)
		out[strings.TrimPrefix(p, "skillbundle/")] = b
		return err
	})
	if err != nil {
		return nil, errs.Wrap(errs.Internal, "The skill bundle inside this build is damaged.", err)
	}
	if _, ok := out["SKILL.md"]; !ok {
		return nil, errs.New(errs.Internal, "The skill bundle inside this build has no SKILL.md.")
	}
	return out, nil
}

var skillVersionRe = regexp.MustCompile(`(?m)^\s+version:\s*"?([0-9][0-9A-Za-z.\-+]*)"?\s*$`)

// bundleVersion reads metadata.version from the SKILL.md front matter.
func bundleVersion(files map[string][]byte) string {
	head, _, _ := strings.Cut(strings.TrimPrefix(string(files["SKILL.md"]), "---\n"), "\n---")
	if m := skillVersionRe.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	return "0"
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type skillState int

const (
	skillMissing skillState = iota
	skillOurs               // a manifest of ours is there
	skillForeign            // something else is there, or a symlink
)

// inspect classifies the target and, for our own folder, reports whether files were edited or added.
func inspect(target string) (state skillState, m skillManifest, modified []string, err error) {
	fi, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return skillMissing, m, nil, nil
	case err != nil:
		return 0, m, nil, errs.Wrap(errs.Internal, "Could not look at the skill folder.", err).WithDetail(target)
	case !fi.IsDir():
		return skillForeign, m, nil, nil
	}
	raw, err := os.ReadFile(filepath.Join(target, skillManifestName)) //nolint:gosec // target is the skill folder
	if err != nil || json.Unmarshal(raw, &m) != nil || m.ManagedBy != skillManagedBy {
		return skillForeign, m, nil, nil
	}
	seen := map[string]bool{skillManifestName: true}
	for rel, want := range m.Files {
		seen[rel] = true
		b, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(rel))) //nolint:gosec // rel comes from our own manifest, checked below
		if err != nil || !safeRel(rel) || sum(b) != want {
			modified = append(modified, rel)
		}
	}
	_ = filepath.WalkDir(target, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if rel, rerr := filepath.Rel(target, p); rerr == nil && !seen[filepath.ToSlash(rel)] {
			modified = append(modified, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(modified)
	return skillOurs, m, modified, nil
}

// safeRel rejects manifest entries that could point outside the skill folder.
func safeRel(rel string) bool {
	return rel != "" && !path.IsAbs(rel) && path.Clean(rel) == rel && !strings.HasPrefix(rel, "../")
}

type skillResult struct {
	Operation    string `json:"operation"`
	Client       string `json:"client,omitempty"`
	Status       string `json:"status"`
	TargetPath   string `json:"targetPath"`
	SkillVersion string `json:"skillVersion,omitempty"`
	BackupPath   string `json:"backupPath,omitempty"`
	DryRun       bool   `json:"dryRun,omitempty"`
}

// write puts the bundle in a new folder beside target and renames it into place.
func writeBundle(target string, files map[string][]byte, version string, now time.Time) error {
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil { //nolint:gosec // skill folders are meant to be readable by the client
		return errs.Wrap(errs.Internal, "Could not create the skills folder.", err).WithDetail(parent)
	}
	tmp, err := os.MkdirTemp(parent, ".dbview-skill-")
	if err != nil {
		return errs.Wrap(errs.Internal, "Could not create a folder for the skill.", err).WithDetail(parent)
	}
	defer func() { _ = os.RemoveAll(tmp) }() // a no-op after a successful rename
	m := skillManifest{ManagedBy: skillManagedBy, SkillVersion: version, CLIVersion: buildinfo.Get().Version, InstalledAt: now.UTC(), Files: map[string]string{}}
	for rel, b := range files {
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil { //nolint:gosec // see above
			return errs.Wrap(errs.Internal, "Could not write the skill.", err)
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil { //nolint:gosec // see above
			return errs.Wrap(errs.Internal, "Could not write the skill.", err)
		}
		m.Files[rel] = sum(b)
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(tmp, skillManifestName), append(raw, '\n'), 0o644); err != nil { //nolint:gosec // see above
		return errs.Wrap(errs.Internal, "Could not write the skill.", err)
	}
	if err := os.Chmod(tmp, 0o755); err != nil { //nolint:gosec // MkdirTemp makes 0700; the client may run as another user
		return errs.Wrap(errs.Internal, "Could not write the skill.", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		return errs.Wrap(errs.Internal, "Could not move the skill into place.", err).WithDetail(target)
	}
	return nil
}

// moveAside renames target to a backup name and returns it.
func moveAside(target string, now time.Time) (string, error) {
	backup := target + ".bak-" + now.UTC().Format("20060102T150405")
	if err := os.Rename(target, backup); err != nil {
		return "", errs.Wrap(errs.Internal, "Could not move the existing folder aside.", err).WithDetail(target)
	}
	return backup, nil
}

// resolveTarget returns the folder the skill lives in and the client it is for.
func (a *app) skillTarget(client, dir string) (target, clientID string, err error) {
	switch {
	case client != "" && dir != "":
		return "", "", errs.New(errs.InvalidArgument, "Use either --client or --dir, not both.")
	case dir != "":
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", "", errs.Wrap(errs.InvalidArgument, "The folder is not valid.", err).WithDetail(dir)
		}
		return filepath.Join(abs, skillDirName), "", nil
	case client == "":
		return "", "", errs.New(errs.InvalidArgument, "Say where the skill goes: --client claude-code, --client codex or --dir <skills folder>.")
	}
	base, err := a.skillsDir(client)
	if err != nil {
		return "", "", err
	}
	return filepath.Join(base, skillDirName), client, nil
}

func (a *app) skillCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "skill", Short: "Install the DBView skill for AI coding tools"}
	var client, dir string
	var force, yes, dryRun bool
	common := func(c *cobra.Command, withForce bool) {
		c.Flags().StringVar(&client, "client", "", "claude-code or codex")
		c.Flags().StringVar(&dir, "dir", "", "a skills folder to use instead of a client's own; the skill goes in <dir>/dbview")
		c.Flags().BoolVar(&dryRun, "dry-run", false, "show what would happen without writing")
		if withForce {
			c.Flags().BoolVar(&force, "force", false, "also replace or remove a folder DBView did not create, or one whose files were edited (moved aside, not deleted); needs --yes")
			c.Flags().BoolVar(&yes, "yes", false, "confirm --force")
		}
	}
	op := func(name, short string) *cobra.Command {
		c := &cobra.Command{
			Use: name, Short: short, Args: cobra.NoArgs,
			RunE: a.run(func(context.Context) (Result, error) {
				target, clientID, err := a.skillTarget(client, dir)
				if err != nil {
					return Result{}, err
				}
				res, err := a.skillOp(name, target, force, yes, dryRun)
				res.Client = clientID
				if err != nil {
					return Result{}, err
				}
				return Result{Data: res, Human: skillHuman(res)}, nil
			}),
		}
		common(c, true)
		return c
	}
	status := &cobra.Command{
		Use: "status", Short: "Show where the skill is installed", Args: cobra.NoArgs,
		RunE: a.run(func(context.Context) (Result, error) {
			list := a.skillStatuses()
			rows := [][]string{{"CLIENT", "STATE", "VERSION", "PATH"}}
			for _, s := range list {
				rows = append(rows, []string{s.Client, s.State, s.Version, s.Path})
			}
			return Result{Data: list, Human: table(rows)}, nil
		}),
	}
	cmd.AddCommand(op("install", "Install the skill (refuses to overwrite a folder DBView did not create)"),
		op("update", "Replace an installed skill with the one in this build"),
		op("uninstall", "Remove the installed skill"), status)
	return cmd
}

func skillHuman(r skillResult) string {
	verb := map[string]string{
		"installed": "Installed", "updated": "Updated", "removed": "Removed", "unchanged": "Already up to date:",
	}[r.Status]
	if r.DryRun {
		return "Would " + r.Operation + " the skill at " + r.TargetPath + ". Nothing was changed."
	}
	s := verb + " the DBView skill at " + r.TargetPath
	if r.BackupPath != "" {
		s += "\nThe previous folder was moved to " + r.BackupPath
	}
	return s
}

// skillOp runs install, update or uninstall against target.
func (a *app) skillOp(op, target string, force, yes, dryRun bool) (skillResult, error) {
	res := skillResult{Operation: op, TargetPath: target, DryRun: dryRun}
	files, err := bundleFiles()
	if err != nil {
		return res, err
	}
	res.SkillVersion = bundleVersion(files)
	state, m, modified, err := inspect(target)
	if err != nil {
		return res, err
	}
	now := a.env.Now()
	conflict := func(msg string) error {
		return errs.New(errs.Conflict, msg).WithDetail(target).WithNextAction("use_force").
			WithHint("Add --force --yes to move it aside and continue; nothing is deleted.")
	}
	// replacing says whether the current folder has to be moved aside before the new one goes in.
	replacing := false
	switch {
	case state == skillForeign:
		if op == "update" || op == "uninstall" {
			return res, errs.New(errs.Conflict, "DBView did not create the folder at that path, so it will not "+op+" it.").WithDetail(target).
				WithHint("Move or remove it yourself if you want DBView to manage the skill there.")
		}
		if !force {
			return res, conflict("A folder or file that DBView did not create is already at that path.")
		}
		replacing = true
	case state == skillMissing && op != "install":
		return res, errs.New(errs.NotFound, "The skill is not installed there.").WithDetail(target).WithHint("Run `dbview skill install` first.")
	case state == skillOurs && op == "install" && len(modified) == 0 && sameBundle(m, files):
		res.Status = "unchanged"
		return res, nil
	case state == skillOurs && op == "install":
		return res, errs.New(errs.Conflict, "The skill is already installed.").WithDetail(target).WithHint("Run `dbview skill update` to replace it with this version.")
	case state == skillOurs && op != "uninstall" && len(modified) == 0 && sameBundle(m, files):
		res.Status = "unchanged"
		return res, nil
	case state == skillOurs && len(modified) > 0:
		if !force {
			return res, conflict("Files in the skill folder were edited or added: " + strings.Join(modified, ", ") + ".")
		}
		replacing = true
	}
	if replacing && !yes && !dryRun {
		return res, needsYes("Moving aside the existing folder at "+target, "continue")
	}
	if dryRun {
		res.Status = map[string]string{"install": "installed", "update": "updated", "uninstall": "removed"}[op]
		return res, nil
	}
	if op == "uninstall" {
		res.Status = "removed"
		if !replacing { // only files DBView wrote: nothing to keep
			if err := os.RemoveAll(target); err != nil {
				return res, errs.Wrap(errs.Internal, "Could not remove the skill.", err).WithDetail(target)
			}
			return res, nil
		}
		res.BackupPath, err = moveAside(target, now)
		return res, err
	}
	var backup string
	if state != skillMissing {
		if backup, err = moveAside(target, now); err != nil {
			return res, err
		}
	}
	if err := writeBundle(target, files, res.SkillVersion, now); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target) // put the old folder back
		}
		return res, err
	}
	if backup != "" && !replacing { // a replaced folder of ours had no edits: the backup is a plain old copy
		_ = os.RemoveAll(backup)
		backup = ""
	}
	res.Status, res.BackupPath = map[string]string{"install": "installed", "update": "updated"}[op], backup
	return res, nil
}

func sameBundle(m skillManifest, files map[string][]byte) bool {
	if len(m.Files) != len(files) {
		return false
	}
	for rel, b := range files {
		if m.Files[rel] != sum(b) {
			return false
		}
	}
	return true
}

type skillStatus struct {
	Client  string `json:"client"`
	State   string `json:"state"` // not-installed, installed, outdated, modified or foreign
	Version string `json:"version,omitempty"`
	Path    string `json:"path"`
}

// skillStatuses reports the skill folder of each client whose home is known.
func (a *app) skillStatuses() []skillStatus {
	files, _ := bundleFiles()
	current := bundleVersion(files)
	var out []skillStatus
	for _, c := range skillClients {
		base, err := a.skillsDir(c.ID)
		if err != nil {
			continue
		}
		target := filepath.Join(base, skillDirName)
		st := skillStatus{Client: c.ID, State: "not-installed", Path: target}
		switch state, m, modified, err := inspect(target); {
		case err != nil:
			st.State = "unreadable"
		case state == skillForeign:
			st.State = "foreign"
		case state == skillOurs:
			st.Version = m.SkillVersion
			switch {
			case len(modified) > 0:
				st.State = "modified"
			case !sameBundle(m, files) || m.SkillVersion != current:
				st.State = "outdated"
			default:
				st.State = "installed"
			}
		}
		out = append(out, st)
	}
	return out
}
