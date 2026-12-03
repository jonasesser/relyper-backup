// Relyper-owned (#106): where an app comes from. An app is either built
// from a Git checkout (Easypanel services deployed from Git, compose
// directories in a checkout), built on this host without Git (Easypanel
// services from uploaded code or a Dockerfile written in the panel), or
// runs images from a registry. Knowing the repository and commit, or the
// image digest, is what it takes to deploy the same app again elsewhere.
package discovery

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/docker"
)

// Origins of an app.
const (
	OriginGit   = "git"   // built from a Git checkout
	OriginBuilt = "built" // built on this host without Git (uploaded code)
	OriginImage = "image" // runs images from a registry
)

// Origin says where the app comes from: OriginGit, OriginBuilt or
// OriginImage ("" for an app without services).
func (a *App) Origin() string {
	if len(a.Git) > 0 {
		return OriginGit
	}
	if len(a.Services) == 0 {
		return ""
	}
	for _, s := range a.Services {
		if BuiltOnHost(s.Image) {
			return OriginBuilt
		}
	}
	return OriginImage
}

// BuiltOnHost reports whether an image was built by Easypanel on this host
// (easypanel/<project>/<service>); such images are in no registry.
func BuiltOnHost(image string) bool {
	return strings.HasPrefix(image, "easypanel/") && !isEasypanelImage(image)
}

// SplitImage splits an image reference into name, tag and digest. The tag
// is "latest" when the reference has neither tag nor digest.
func SplitImage(ref string) (name, tag, digest string) {
	name = ref
	if i := strings.Index(name, "@"); i >= 0 {
		name, digest = name[:i], name[i+1:]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name, tag = name[:i], name[i+1:]
	}
	if tag == "" && digest == "" {
		tag = "latest"
	}
	return name, tag, digest
}

// refDigest returns repo@sha256:… when the reference pins a digest (Swarm
// services often do).
func refDigest(ref string) string {
	name, _, digest := SplitImage(ref)
	if strings.HasPrefix(digest, "sha256:") {
		return name + "@" + digest
	}
	return ""
}

// findImages adds the registry digest and build time of every service's
// image. A Docker guard older than #106 refuses the image inspect; then
// only the image ID is known, and findImages reports the refusal.
func findImages(ctx context.Context, c *docker.Client, apps []App) (refused bool) {
	type info struct {
		digests []string
		created string
	}
	cache := map[string]*info{}
	for ai := range apps {
		for si := range apps[ai].Services {
			s := &apps[ai].Services[si]
			if s.ImageID == "" {
				continue
			}
			in, ok := cache[s.ImageID]
			if !ok {
				if len(cache) < 300 && !refused {
					d, err := c.InspectImage(ctx, s.ImageID)
					var ae *docker.APIError
					if errors.As(err, &ae) && ae.Status == http.StatusForbidden {
						refused = true
					}
					if err == nil {
						in = &info{digests: d.RepoDigests}
						if t, err := time.Parse(time.RFC3339Nano, d.Created); err == nil && !t.IsZero() {
							in.created = t.UTC().Format(time.RFC3339)
						}
					}
				}
				cache[s.ImageID] = in
			}
			if in == nil {
				continue
			}
			s.ImageCreated = in.created
			if s.ImageDigest == "" {
				s.ImageDigest = pickDigest(s.Image, in.digests)
			}
		}
	}
	return refused
}

// pickDigest picks the registry digest of the image's own repository.
func pickDigest(image string, digests []string) string {
	repo := imageRepo(image)
	for _, d := range digests {
		if name, _, ok := strings.Cut(d, "@"); ok && imageRepo(name) == repo {
			return d
		}
	}
	if len(digests) > 0 {
		return digests[0]
	}
	return ""
}

// findGit reads the Git checkouts the apps are built from: the code folder
// of every Easypanel service and the compose directories (or a parent up
// to two levels, for compose files in a subfolder of a repository).
func findGit(inv *Inventory) {
	var epHost, epLocal string
	for _, d := range inv.Docker.EasypanelConfig {
		if d.BackupPath != "" && isDir(filepath.Join(d.BackupPath, "projects")) {
			epHost, epLocal = d.HostPath, d.BackupPath
			break
		}
	}
	for ai := range inv.Apps {
		a := &inv.Apps[ai]
		if a.Kind == KindGroup {
			continue
		}
		seen := map[string]bool{}
		if a.Kind == KindEasypanel && a.Project != "" && epLocal != "" {
			if svc, ok := strings.CutPrefix(a.ID, KindEasypanel+":"+a.Project+"_"); ok && !strings.ContainsAny(svc, "/\\") && svc != ".." {
				rel := filepath.Join("projects", a.Project, svc, "code")
				if g := ReadGit(filepath.Join(epLocal, rel)); g != nil {
					g.Service = svc
					g.Path = path.Join(epHost, filepath.ToSlash(rel))
					seen[g.Path] = true
					a.Git = append(a.Git, *g)
				}
			}
		}
		for _, d := range a.ConfigDirs {
			if d.BackupPath == "" {
				continue
			}
			host, local := d.HostPath, d.BackupPath
			for up := 0; up <= 2 && strings.Count(strings.TrimSuffix(host, "/"), "/") >= 2; up++ {
				if seen[host] {
					break
				}
				if g := ReadGit(local); g != nil {
					g.Path = host
					seen[host] = true
					a.Git = append(a.Git, *g)
					break
				}
				host, local = path.Dir(host), filepath.Dir(local)
			}
		}
	}
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// AppSource sums up where an app comes from.
type AppSource struct {
	Origin string        `json:"origin"`
	Git    []GitSource   `json:"git,omitempty"`
	Images []ImageSource `json:"images,omitempty"`
}

// ImageSource is the image one service runs.
type ImageSource struct {
	Service string `json:"service"`
	// Image is the reference as deployed; Name and Tag split it.
	Image string `json:"image"`
	Name  string `json:"name"`
	Tag   string `json:"tag,omitempty"`
	// Digest pins the exact image in its registry (repo@sha256:…).
	Digest string `json:"digest,omitempty"`
	ID     string `json:"id,omitempty"`
	// Created is when the image was built.
	Created string `json:"created,omitempty"`
	// Built: built on this host (Easypanel, from Git or uploaded code); it
	// is in no registry and is built again on deploy.
	Built bool `json:"built,omitempty"`
}

// Source returns where the app comes from; nil for an app without
// services.
func (a *App) Source() *AppSource {
	o := a.Origin()
	if o == "" {
		return nil
	}
	src := &AppSource{Origin: o, Git: a.Git}
	for _, s := range a.Services {
		if s.Image == "" {
			continue
		}
		name, tag, digest := SplitImage(s.Image)
		is := ImageSource{Service: s.Name, Image: s.Image, Name: name, Tag: tag, Digest: s.ImageDigest, ID: s.ImageID, Created: s.ImageCreated, Built: BuiltOnHost(s.Image)}
		if is.Digest == "" && strings.HasPrefix(digest, "sha256:") {
			is.Digest = name + "@" + digest
		}
		if is.Built {
			is.Digest = ""
		}
		src.Images = append(src.Images, is)
	}
	return src
}

// ShortID shortens a commit or image ID for display.
func ShortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
