// relyper: Relyper Backup addition, not part of upstream Backrest.

package mcp

import (
	"slices"
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

func TestMaxConnectionsFTP(t *testing.T) {
	r := &v1.Repo{Uri: "rclone:myftp:backups", Env: []string{"RCLONE_CONFIG_MYFTP_TYPE=ftp", "RCLONE_CONFIG_MYFTP_HOST=ftp.example.com"}}
	if err := applyMaxConnections(r, 3); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Env, "RCLONE_CONFIG_MYFTP_CONCURRENCY=3") || len(r.Flags) != 0 {
		t.Fatalf("env %v flags %v", r.Env, r.Flags)
	}
	if got := maxConnections(r); got != 3 {
		t.Fatalf("maxConnections = %d", got)
	}
	if err := applyMaxConnections(r, 4); err != nil {
		t.Fatal(err)
	}
	if len(r.Env) != 3 || maxConnections(r) != 4 {
		t.Fatalf("env %v", r.Env)
	}
	if err := applyMaxConnections(r, 0); err != nil {
		t.Fatal(err)
	}
	if len(r.Env) != 2 || maxConnections(r) != 0 {
		t.Fatalf("env %v", r.Env)
	}
}

func TestMaxConnectionsOtherBackends(t *testing.T) {
	r := &v1.Repo{Uri: "sftp:u123456@backup.example.com:/r", Flags: []string{"--option=sftp.args=-oBatchMode=yes"}}
	if err := applyMaxConnections(r, 2); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Flags, "--option=sftp.connections=2") || maxConnections(r) != 2 {
		t.Fatalf("flags %v", r.Flags)
	}
	if err := applyMaxConnections(r, 0); err != nil {
		t.Fatal(err)
	}
	if len(r.Flags) != 1 {
		t.Fatalf("flags %v", r.Flags)
	}
	// rclone remote that is not FTP: restic's rclone.connections.
	rc := &v1.Repo{Uri: "rclone:drive:x", Env: []string{"RCLONE_CONFIG_DRIVE_TYPE=drive"}}
	if err := applyMaxConnections(rc, 2); err != nil || !slices.Contains(rc.Flags, "--option=rclone.connections=2") {
		t.Fatalf("flags %v err %v", rc.Flags, err)
	}
	if err := applyMaxConnections(&v1.Repo{Uri: "/data/repo"}, 2); err == nil {
		t.Fatal("local repository accepted max_connections")
	}
	if err := applyMaxConnections(r, 1000); err == nil {
		t.Fatal("too large value accepted")
	}
}
