// Relyper-owned (#106): where an app comes from, in words for the disaster
// recovery report and the app recovery guide.
package infra

import (
	"fmt"
	"strings"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
)

// day returns the date part of an RFC 3339 time.
func day(rfc string) string {
	if len(rfc) >= 10 {
		return rfc[:10]
	}
	return rfc
}

// gitLine describes a Git checkout in one Markdown line.
func gitLine(g discovery.GitSource) string {
	var b strings.Builder
	if g.Service != "" {
		fmt.Fprintf(&b, "%s: ", g.Service)
	}
	b.WriteString("Git ")
	if g.URL != "" {
		fmt.Fprintf(&b, "`%s`", g.URL)
	} else {
		b.WriteString("(no remote URL recorded)")
	}
	if g.Branch != "" {
		fmt.Fprintf(&b, ", branch `%s`", g.Branch)
	}
	if g.Commit != "" {
		fmt.Fprintf(&b, ", commit `%s`", g.Commit)
	}
	var about []string
	if g.CommitTime != "" {
		about = append(about, day(g.CommitTime))
	}
	if g.Author != "" {
		about = append(about, g.Author)
	}
	if g.Subject != "" {
		about = append(about, "\""+strings.ReplaceAll(g.Subject, "`", "'")+"\"")
	}
	if len(about) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(about, ", "))
	}
	fmt.Fprintf(&b, "; checkout `%s`", g.Path)
	if g.UpdatedAt != "" {
		fmt.Fprintf(&b, ", last updated %s", day(g.UpdatedAt))
	}
	return b.String()
}

// imageLine describes the image of a service in one Markdown line.
func imageLine(im discovery.ImageSource) string {
	var b strings.Builder
	ref := im.Name
	if im.Tag != "" {
		ref += ":" + im.Tag
	}
	fmt.Fprintf(&b, "%s: image `%s`", im.Service, ref)
	switch {
	case im.Built:
		b.WriteString(", built on this host by Easypanel (in no registry, built again on deploy)")
	case im.Digest != "":
		fmt.Fprintf(&b, ", digest `%s`", im.Digest)
	default:
		b.WriteString(", registry digest unknown")
	}
	if im.ID != "" && im.Digest == "" {
		fmt.Fprintf(&b, ", image ID `%s`", discovery.ShortID(im.ID))
	}
	if im.Created != "" {
		fmt.Fprintf(&b, ", built %s", day(im.Created))
	}
	return b.String()
}

// sourceLines describes where an app comes from, one Markdown line each,
// and says how to get the same code or image again.
func sourceLines(src *discovery.AppSource) []string {
	if src == nil {
		return nil
	}
	var out []string
	for _, g := range src.Git {
		out = append(out, gitLine(g))
	}
	for _, im := range src.Images {
		out = append(out, imageLine(im))
	}
	switch src.Origin {
	case discovery.OriginGit:
		out = append(out, "To deploy the same code again, point the service at this repository and branch and check out this commit.")
	case discovery.OriginBuilt:
		out = append(out, "Built from code uploaded or written in Easypanel, without Git: that code is in the plan of Easypanel itself ("+DefaultPlanID(discovery.EasypanelSystemID)+").")
	case discovery.OriginImage:
		for _, im := range src.Images {
			if im.Digest != "" {
				out = append(out, "To run exactly the same image again, pull it by digest: `docker pull "+im.Digest+"`.")
				break
			}
		}
	}
	return out
}
