// Package easypanel is Relyper-owned. It decides which files of an Easypanel
// installation (/etc/easypanel) the plan of Easypanel itself backs up: the
// settings and, from every service folder, what is needed to deploy the
// service again. The plan asks for this list right before every backup
// (relyper-dbdump easypanel-paths), so services added later are backed up
// without changing the plan.
package easypanel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// PathsFileName is the file the hook writes the paths to; the plan reads it
// with restic --files-from-verbatim.
const PathsFileName = "easypanel-paths.txt"

// PathsDir is the directory below the dump directory that holds the paths
// file. App dump directories are slugs, which never start with "_".
const PathsDir = "_easypanel"

// Item is one path the plan takes by default.
type Item struct {
	Path    string
	Service string // project_service, empty for settings
	Label   string
}

// Source is where the code of an Easypanel service comes from.
type Source struct {
	Service string `json:"service"` // project/service
	// Source: git, upload, image, unknown.
	Source string `json:"source"`
	Image  string `json:"image,omitempty"`
	Code   bool   `json:"code"` // code/ is backed up
	Reason string `json:"reason"`
}

// BuildPatterns are rebuilt on deploy: Git data, dependencies and build
// output. The plan excludes them everywhere.
var BuildPatterns = []string{".git", "node_modules", ".next", ".nuxt", ".svelte-kit", ".turbo", "dist", "build", ".cache", "__pycache__", ".venv", "venv", "target"}

// deployFile matches the files needed to deploy a service again.
var deployFile = regexp.MustCompile(`(?i)^(\.env.*|.*compose.*\.ya?ml|dockerfile.*|containerfile|.*\.dockerfile|nixpacks\.toml|procfile|caddyfile|.*\.conf)$`)

// Entries lists the entries of an Easypanel directory without the projects
// directory (app data is in the app plans).
func Entries(root string) []string {
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.Name() == "projects" {
			continue
		}
		out = append(out, filepath.Join(root, e.Name()))
	}
	return out
}

// EntryLabel says what an entry of /etc/easypanel holds and whether the plan
// takes it by default.
func EntryLabel(name string) (string, bool) {
	switch name {
	case "data":
		return "Easypanel settings database: projects, services, environment variables, domains, ports, deploy sources", true
	case "traefik":
		return "Easypanel: Traefik routes and TLS certificates (domains)", true
	case "backups":
		return "Easypanel's own backup files (database backups made by Easypanel)", false
	case "actions":
		return "Easypanel deploy and action history (logs)", false
	case "logs", "tmp", "cache":
		return "Easypanel " + name + "/", false
	default:
		return "Easypanel: " + name, true
	}
}

// Folders lists the (project, service) folders below <root>/projects, also
// of services that are not running.
func Folders(root string) [][2]string {
	var out [][2]string
	projects, _ := os.ReadDir(filepath.Join(root, "projects"))
	for _, pr := range projects {
		if !pr.IsDir() {
			continue
		}
		svcs, _ := os.ReadDir(filepath.Join(root, "projects", pr.Name()))
		for _, sv := range svcs {
			if sv.IsDir() {
				out = append(out, [2]string{pr.Name(), sv.Name()})
			}
		}
	}
	return out
}

// Images returns the image of a running Easypanel service, "" if unknown.
func Images(inv *discovery.Inventory) func(project, service string) string {
	return func(project, service string) string {
		if inv == nil {
			return ""
		}
		if a := inv.Find(discovery.KindEasypanel + ":" + project + "_" + service); a != nil {
			for _, sv := range a.Services {
				if sv.Image != "" {
					return sv.Image
				}
			}
		}
		return ""
	}
}

// SourceOf tells where a service's code comes from. Easypanel builds
// services from Git or uploaded code into images named easypanel/<project>/
// <service>; services from a Docker image or an app template run that image.
func SourceOf(codeDir, image string) (string, string) {
	if st, err := os.Stat(filepath.Join(codeDir, ".git")); err == nil && st.IsDir() {
		return "git", "from Git; fetched again on deploy"
	}
	switch {
	case image == "":
		return "unknown", "service not running, source unknown; only deployment files"
	case strings.HasPrefix(image, "easypanel/"):
		return "upload", "uploaded or written in Easypanel (built by Easypanel, no Git)"
	default:
		return "image", "runs the image " + image + " (Docker image or app template); nothing to keep"
	}
}

// RestoreItems returns what the plan takes from a service folder: the
// deployment files at the top of code/ and the files at the top of the
// service folder; the whole code/ only for code that was uploaded (build
// output is excluded by BuildPatterns). Never volumes/ or other folders,
// which hold mounted app data.
func RestoreItems(dir, project, service, image string) ([]Item, Source) {
	name := project + "/" + service
	svc := project + "_" + service
	codeDir := filepath.Join(dir, "code")
	source, reason := SourceOf(codeDir, image)
	src := Source{Service: name, Source: source, Image: image, Reason: reason}
	var out []Item
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, src
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.Name() == "code" && e.IsDir():
			if source == "upload" {
				src.Code = true
				out = append(out, Item{Path: p, Service: svc, Label: name + ": code/ (uploaded, no Git; without dependencies and build output)"})
				continue
			}
			files, _ := os.ReadDir(p)
			for _, f := range files {
				if f.Type().IsRegular() && deployFile.MatchString(f.Name()) {
					out = append(out, Item{Path: filepath.Join(p, f.Name()), Service: svc, Label: name + ": " + f.Name() + " (deployment file; code " + source + ")"})
				}
			}
		case e.Type().IsRegular():
			out = append(out, Item{Path: p, Service: svc, Label: name + ": " + e.Name()})
		}
		// volumes/ and other folders (data/, mounts) hold data the service
		// mounts; it belongs to the plan of the app.
	}
	return out, src
}

// DefaultPaths returns every path the plan takes by default right now: the
// wanted settings entries and the restore items of every service folder.
func DefaultPaths(root string, image func(project, service string) string) []string {
	var out []string
	for _, e := range Entries(root) {
		if _, wanted := EntryLabel(filepath.Base(e)); wanted {
			out = append(out, e)
		}
	}
	for _, ps := range Folders(root) {
		items, _ := RestoreItems(filepath.Join(root, "projects", ps[0], ps[1]), ps[0], ps[1], image(ps[0], ps[1]))
		for _, it := range items {
			out = append(out, it.Path)
		}
	}
	return out
}

// ReadPaths reads a paths file written by WritePaths.
func ReadPaths(file string) ([]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

// WritePaths writes the paths, one per line, atomically.
func WritePaths(file string, paths []string) error {
	if len(paths) == 0 {
		return errors.New("no Easypanel files found")
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) || strings.ContainsAny(p, "\n\r") {
			return fmt.Errorf("refusing path %q", p)
		}
	}
	sort.Strings(paths)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(paths, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// Refresh writes the paths the plan takes now to file. image is nil when
// the Docker API cannot be reached: then the source of a service's code is
// unknown, so code folders the last list took are kept as long as they
// exist, instead of being dropped silently.
func Refresh(root, file string, image func(project, service string) string) ([]string, error) {
	if st, err := os.Stat(filepath.Join(root, "data")); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s does not look like the Easypanel directory (no data/); is /etc/easypanel mounted?", root)
	}
	fallback := image == nil
	if fallback {
		image = func(string, string) string { return "" }
	}
	paths := DefaultPaths(root, image)
	if fallback {
		seen := map[string]bool{}
		for _, p := range paths {
			seen[p] = true
		}
		prev, _ := ReadPaths(file)
		projects := filepath.Join(root, "projects") + "/"
		for _, p := range prev {
			if seen[p] || !strings.HasPrefix(p, projects) {
				continue
			}
			if _, err := os.Lstat(p); err == nil {
				paths = append(paths, p)
				seen[p] = true
			}
		}
	}
	return paths, WritePaths(file, paths)
}
