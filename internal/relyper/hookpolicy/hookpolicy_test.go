// Relyper-owned tests of the hook command policy.
package hookpolicy

import "testing"

func TestCheck(t *testing.T) {
	good := []string{
		"relyper-dbdump dump --dir '/data/relyper/dumps' 'compose:shop'",
		"/usr/local/bin/relyper-dbdump dump --dir '/data/relyper/dumps' 'easypanel:blog_db'",
		"relyper-appexport budget --dir '/data/relyper/app-exports/acme/budget-1b2c' '1b2c-3d4e_5'",
		"relyper-dbdump dump --dir '/data/relyper/dumps' 'dbset:kunden' 'easypanel:hosting_db|db|shop' 'compose:cache|redis|*'",
		"relyper-dbdump dump --dir '/data/relyper/dumps' 'dbset:budget' 'easypanel:hosting_budget|budget|/var/lib/docker/volumes/hosting_budget_data/_data/server-files/account.sqlite'",
		"relyper-dbdump dump --dir '/data/relyper/dumps' 'dbset:all' 'easypanel:hosting_db|db|*' 'easypanel:hosting_db|db|!legacy' 'easypanel:hosting_budget|budget|*' 'easypanel:hosting_budget|budget|!/v/_data/old.sqlite'",
		"relyper-dbdump easypanel-paths --root '/etc/easypanel' --out '/data/relyper/dumps/_easypanel/easypanel-paths.txt'",
	}
	bad := []string{
		"relyper-dbdump easypanel-paths --root '/etc/easypanel' --out '/x'; id",
		"relyper-dbdump easypanel-paths --root '/etc/$(id)' --out '/x'",
		"relyper-dbdump easypanel-paths --out '/x'",
		"id",
		"relyper-dbdump dump --dir '/data' 'compose:shop'; id",
		"relyper-dbdump dump --dir '/data' 'compose:shop'\nid",
		"relyper-dbdump dump --dir '/data' 'compose:$(id)'",
		"x;relyper-dbdump dump --dir '/data' 'compose:shop'",
		"#!/bin/sh\nrelyper-dbdump dump --dir '/data' 'compose:shop'",
		"relyper-dbdump dump --dir '/da'ta' 'compose:shop'",
		"relyper-appexport budget --dir '/data' 'u1'; id",
		"relyper-appexport budget --dir '/data' 'u$(id)'",
		"relyper-appexport other --dir '/data' 'u1'",
		"relyper-dbdump dump --dir '/data' 'dbset:k' 'compose:a|db|x'; id",
		"relyper-dbdump dump --dir '/data' 'dbset:k' 'compose:a|db|$(id)'",
		"relyper-dbdump dump --dir '/data' 'dbset:k' 'compose:a|db|-x'",
		"relyper-dbdump dump --dir '/data' 'dbset:k' 'compose:a|db|/x/$(id)'",
		"relyper-dbdump dump --dir '/data' 'dbset:k' 'compose:a|db|!*'",
	}
	t.Setenv("RELYPER_HOOK_COMMANDS", "")
	for _, c := range bad {
		if Check(c) != nil {
			t.Fatalf("default mode refused %q", c)
		}
	}
	t.Setenv("RELYPER_HOOK_COMMANDS", "dbdump")
	for _, c := range good {
		if err := Check(c); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
	for _, c := range bad {
		if Check(c) == nil {
			t.Errorf("%q allowed", c)
		}
	}
	t.Setenv("RELYPER_HOOK_COMMANDS", "dbdmup") // typo: strict
	if Check("id") == nil {
		t.Error("typo in the mode must not allow everything")
	}
}
