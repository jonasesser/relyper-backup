// Command relyper-dbdump is Relyper-owned. Relyper Backup puts it into the
// "before backup" hook of app backup plans:
//
//	relyper-dbdump dump --dir /data/relyper/dumps compose:shop
//	relyper-dbdump dump --dir /data/relyper/dumps dbset:main 'compose:shop|db|shop' 'compose:crm|mongo|*'
//
// relyper-dbdump easypanel-paths lists the Easypanel files of the plan of
// Easypanel itself (see easypanel.go).
//
// The second form is a database plan: it dumps the chosen databases
// (app|service|database, "*" for the whole server) into <dir>/<key>.
//
// It finds the app's database containers through the Docker API, dumps every
// database with its own tool and writes the dumps and a manifest to
// <dir>/<app>. The backup then picks them up. A failed dump exits non-zero,
// so the hook fails the backup instead of saving a stale dump silently.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/garethgeorge/backrest/internal/env"
	"github.com/garethgeorge/backrest/internal/relyper/dbdump"
	"github.com/garethgeorge/backrest/internal/relyper/discovery"
	"github.com/garethgeorge/backrest/internal/relyper/docker"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "easypanel-paths" {
		easypanelPaths(os.Args[2:])
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "dump" {
		fmt.Fprintln(os.Stderr, "usage: relyper-dbdump dump --dir <dump directory> <app id>")
		os.Exit(2)
	}
	fs := flag.NewFlagSet("dump", flag.ExitOnError)
	dir := fs.String("dir", "", "dump directory")
	timeout := fs.Duration("timeout", 2*time.Hour, "maximum duration")
	_ = fs.Parse(os.Args[2:])
	if *dir == "" || fs.NArg() < 1 || !discovery.ValidAppID(fs.Arg(0)) || (fs.NArg() > 1) != strings.HasPrefix(fs.Arg(0), dbdump.SetKeyPrefix) {
		fmt.Fprintln(os.Stderr, "usage: relyper-dbdump dump --dir <dump directory> <app id> | dbset:<name> <app|service|database>...")
		os.Exit(2)
	}
	var sel []dbdump.Selection
	for _, a := range fs.Args()[1:] {
		x, err := dbdump.ParseSelection(a)
		if err != nil {
			fmt.Fprintln(os.Stderr, "relyper-dbdump:", err)
			os.Exit(2)
		}
		sel = append(sel, x)
	}
	if err := run(*dir, fs.Arg(0), sel, *timeout); err != nil {
		fmt.Fprintln(os.Stderr, "relyper-dbdump:", err)
		os.Exit(1)
	}
}

func run(dir, appID string, sel []dbdump.Selection, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c, err := docker.New(docker.EndpointFromEnv())
	if err != nil {
		return err
	}
	pm, err := discovery.PathMapFromEnv()
	if err != nil {
		return err
	}
	inv := discovery.Discover(ctx, c, discovery.Options{PathMap: pm, SelfID: discovery.SelfContainerID()})
	if !inv.Docker.Available {
		return fmt.Errorf("docker not available at %s: %s", inv.Docker.Endpoint, inv.Docker.Error)
	}
	// Tag groups (group:<tag>) are formed from the tags next to the config.
	if tags, err := discovery.LoadTags(discovery.TagsPath(env.ConfigFilePath())); err == nil {
		inv.ApplyTags(tags)
	}
	if len(sel) > 0 {
		m, err := dbdump.DumpSet(ctx, c, inv, appID, sel, dir, os.Stdout)
		if err != nil {
			return err
		}
		fmt.Printf("%d database dump(s) of %s written to %s\n", len(m.Dumps), appID, dbdump.Dir(dir, appID))
		return nil
	}
	app := inv.Find(appID)
	if app == nil {
		return fmt.Errorf("app %s not found on this Docker host", appID)
	}
	m, err := dbdump.DumpApp(ctx, c, app, dir, os.Stdout)
	if err != nil {
		return err
	}
	fmt.Printf("%d database dump(s) of %s written to %s\n", len(m.Dumps), appID, dbdump.Dir(dir, appID))
	return nil
}
