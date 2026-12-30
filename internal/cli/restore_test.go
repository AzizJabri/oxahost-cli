package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AzizJabri/oxahost-cli/internal/backup"
	"github.com/AzizJabri/oxahost-cli/internal/session"
)

func TestBackupAndRestore(t *testing.T) {
	p := fakePortal(t, true)
	file := filepath.Join(t.TempDir(), "zone.json")
	run("dns", "backup", "example.tn", "-o", file).expect(t, 0, "Saved 6 records of example.tn to "+file)
	run("dns", "backup", "example.tn", "-o", file).expect(t, 1, "Error:")
	run("dns", "restore", "example.tn", file).expect(t, 0, "Nothing to restore")
	var f backup.File
	run("dns", "backup", "example.tn", "-o", "-").expect(t, 0).json(t, &f)
	if len(f.Records) != 6 {
		t.Errorf("%d records", len(f.Records))
	}

	run("dns", "delete", "example.tn", "12", "-y").expect(t, 0)
	run("dns", "set", "example.tn", "-t", "TXT", "-n", "@", "-c", "verify=1").expect(t, 0)
	run("dns", "add", "example.tn", "-t", "A", "-n", "new", "-c", "192.0.2.7").expect(t, 0)
	posts := len(p.Posts())
	show := []string{"~ change TXT @ verify=1 -> v=spf1 include:_spf.example.net ~all",
		"+ add    A www 192.0.2.10  (ttl 3600)  [the panel no longer accepts TTL 14440]",
		"kept (--exact deletes them): 1 record\n", "= A new 192.0.2.7"}
	run("dns", "restore", "example.tn", file, "--dry-run").expect(t, 0, show...)
	run("dns", "restore", "example.tn", file).expect(t, 1, append(show, "Make 2 changes to example.tn?", "Nothing was changed")...)
	runInput("n\n", "dns", "restore", "example.tn", file).expect(t, 1, "Aborted")
	if len(p.Posts()) != posts {
		t.Fatal("something was written")
	}
	type result struct {
		Applied                int
		Changes, Kept, Skipped []any
	}
	var dry, exact result
	run("--json", "dns", "restore", "example.tn", file, "--dry-run", "--exact").expect(t, 0).json(t, &dry)
	if dry.Applied != 0 || len(dry.Changes) != 3 || len(dry.Kept) != 0 || dry.Skipped == nil {
		t.Errorf("%+v", dry)
	}
	runInput("y\n", "dns", "restore", "example.tn", file).expect(t, 0, "Done: + add    A www", "Restored: 2 changes made.")
	if p.Find("www.example.tn.") == nil || p.Find("new.example.tn.") == nil {
		t.Error("wrong records")
	}
	run("--json", "dns", "restore", "example.tn", file, "--exact", "-y").expect(t, 0).json(t, &exact)
	if exact.Applied != 1 || p.Find("new.example.tn.") != nil || p.Find("example.tn.").Type != "SOA" {
		t.Errorf("%+v", exact)
	}
}

func TestRestoreFailures(t *testing.T) {
	p := fakePortal(t, true)
	file := filepath.Join(t.TempDir(), "zone.json")
	run("dns", "backup", "example.tn", "-o", file).expect(t, 0)
	run("dns", "delete", "example.tn", "12", "-y").expect(t, 0)
	run("dns", "add", "example.tn", "-t", "CNAME", "-n", "www", "-c", "x.example.tn").expect(t, 0)
	run("dns", "restore", "example.tn", file, "--dry-run").expect(t, 0, "! skip    A www 192.0.2.10: www now has a CNAME")
	run("dns", "restore", "example.tn", file, "-y").expect(t, 1, "1 record of the backup could not be put back")
	p.IgnoreWrites = true
	run("dns", "restore", "example.tn", file, "--exact", "-y").expect(t, 1, "0 of 2 changes made, then it stopped", "Run the same command again")
	p.IgnoreWrites = false
	run("dns", "restore", "example.tn", file, "--exact", "-y").expect(t, 0, "Restored: 2 changes made.")
	run("dns", "restore", "example.tn", "nofile").expect(t, 1, "There is no backup 'nofile'")
	p.LoggedOut = true
	run("dns", "restore", "example.tn", file, "-y").expect(t, 2)
	run("dns", "backup", "example.tn").expect(t, 2)
}

func TestAutomaticBackups(t *testing.T) {
	fakePortal(t, true)
	run("dns", "restore", "example.tn").expect(t, 0, "No automatic backups")
	set := []string{"dns", "set", "example.tn", "-t", "TXT", "-n", "_dmarc", "-c", "oops"}
	run(set...).expect(t, 0, "Backup of the zone before this change: ")
	if r := run(set...).expect(t, 0); strings.Contains(r.stderr, "Backup") {
		t.Error("a backup although nothing changed")
	}
	var list []struct {
		Name    string
		Records int
	}
	run("--json", "dns", "restore", "example.tn").expect(t, 0).json(t, &list)
	if len(list) != 1 || list[0].Records != 6 {
		t.Fatalf("%+v", list)
	}
	run("dns", "restore", "example.tn").expect(t, 0, "BACKUP", list[0].Name)
	run("dns", "restore", "example.tn", list[0].Name, "-y").expect(t, 0, "oops -> v=DMARC1; p=none & rua=x", "Restored: 1 change made.")
	if all, _ := backup.ListAuto("example.tn"); len(all) != 2 {
		t.Errorf("%d backups, want one more before the restore", len(all))
	}

	// A backup that cannot be saved does not stop the change.
	dir := filepath.Join(session.ConfigDir(), "backups")
	os.RemoveAll(dir)
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	run(set...).expect(t, 0, "Warning: the zone could not be backed up", "Record set.")
}
