// Relyper-owned test.
package repo

import (
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

func TestRelyperFTPConcurrency(t *testing.T) {
	ftp := func(env ...string) *v1.Repo {
		return &v1.Repo{Uri: "rclone:relyperftp:", Env: append([]string{"RCLONE_CONFIG_RELYPERFTP_TYPE=ftp"}, env...)}
	}
	cases := []struct {
		name string
		repo *v1.Repo
		want int
	}{
		{"ftp with limit", ftp("RCLONE_CONFIG_RELYPERFTP_CONCURRENCY=3"), 3},
		{"ftp without limit", ftp(), 0},
		{"not ftp", &v1.Repo{Uri: "rclone:s3x:", Env: []string{"RCLONE_CONFIG_S3X_TYPE=s3", "RCLONE_CONFIG_S3X_CONCURRENCY=3"}}, 0},
		{"other remote", &v1.Repo{Uri: "rclone:other:", Env: ftp("RCLONE_CONFIG_RELYPERFTP_CONCURRENCY=3").Env}, 0},
		{"sftp", &v1.Repo{Uri: "sftp:u123456@backup.example.com:/r"}, 0},
	}
	for _, c := range cases {
		if got := relyperFTPConcurrency(c.repo); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
	if len(relyperConnectionOptions(ftp("RCLONE_CONFIG_RELYPERFTP_CONCURRENCY=3"))) != 1 {
		t.Error("expected an rclone.connections option")
	}
	r := ftp("RCLONE_CONFIG_RELYPERFTP_CONCURRENCY=3")
	r.Flags = []string{"--option=rclone.connections=2"}
	if relyperConnectionOptions(r) != nil {
		t.Error("an explicit rclone.connections flag must win")
	}
}
