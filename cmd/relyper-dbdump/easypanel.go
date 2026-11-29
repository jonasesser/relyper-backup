// Relyper-owned: the easypanel-paths command of relyper-dbdump.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/docker"
	"github.com/garethgeorge/backrest/internal/relyper/easypanel"
)

// easypanelPaths lists the Easypanel files the plan of Easypanel itself
// backs up into --out, right before every backup:
//
//	relyper-dbdump easypanel-paths --root /etc/easypanel --out /data/relyper/dumps/_easypanel/easypanel-paths.txt
//
// restic reads the list with --files-from-verbatim, so services added in
// Easypanel later are backed up without changing the plan.
func easypanelPaths(args []string) {
	fs := flag.NewFlagSet("easypanel-paths", flag.ExitOnError)
	root := fs.String("root", "", "Easypanel directory as mounted into Relyper Backup")
	out := fs.String("out", "", "file to write the paths to")
	timeout := fs.Duration("timeout", 2*time.Minute, "maximum duration of the Docker discovery")
	_ = fs.Parse(args)
	if *root == "" || *out == "" || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: relyper-dbdump easypanel-paths --root <easypanel directory> --out <file>")
		os.Exit(2)
	}
	// The images tell uploaded code apart from Git and image services.
	var image func(string, string) string
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if c, err := docker.New(docker.EndpointFromEnv()); err == nil {
		if pm, err := discovery.PathMapFromEnv(); err == nil {
			inv := discovery.Discover(ctx, c, discovery.Options{PathMap: pm, SelfID: discovery.SelfContainerID()})
			if inv.Docker.Available {
				image = easypanel.Images(inv)
			} else {
				fmt.Fprintln(os.Stderr, "relyper-dbdump: warning: Docker not available ("+inv.Docker.Error+"); keeping the code folders of the last list")
			}
		}
	} else {
		fmt.Fprintln(os.Stderr, "relyper-dbdump: warning:", err, "; keeping the code folders of the last list")
	}
	paths, err := easypanel.Refresh(*root, *out, image)
	if err != nil {
		fmt.Fprintln(os.Stderr, "relyper-dbdump:", err)
		os.Exit(1)
	}
	fmt.Printf("%d Easypanel paths listed in %s\n", len(paths), *out)
}
