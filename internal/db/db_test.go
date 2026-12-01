package db

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "sub", "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestOpenCreatesPrivateFileAndAppliesMigrationsOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	path := filepath.Join(dir, "agos.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
	}
	if err := d.Set("k", "v"); err != nil { // makes sure the WAL files exist
		t.Fatal(err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		fi, err := os.Stat(path + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", suffix, fi.Mode().Perm())
		}
	}
	var mode string
	d.sql.QueryRow(`PRAGMA journal_mode`).Scan(&mode)
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var fk int
	d.sql.QueryRow(`PRAGMA foreign_keys`).Scan(&fk)
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
	d.Close()

	d, err = Open(path) // twice is safe
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var n int
	d.sql.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	if n != 10 {
		t.Errorf("schema_migrations rows = %d, want 10", n)
	}
}

func TestSettings(t *testing.T) {
	d := openTemp(t)
	if _, ok, err := d.Get("mover.base"); err != nil || ok {
		t.Fatalf("missing key: ok=%v err=%v", ok, err)
	}
	if got := d.GetDefault("disk.minFreePercent", "5"); got != "5" {
		t.Errorf("default = %q", got)
	}
	if err := d.Set("mover.base", "/data"); err != nil {
		t.Fatal(err)
	}
	if err := d.Set("mover.base", "/data2"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := d.Get("mover.base")
	if err != nil || !ok || v != "/data2" {
		t.Errorf("Get = %q %v %v", v, ok, err)
	}
	if got := d.GetDefault("mover.base", "x"); got != "/data2" {
		t.Errorf("GetDefault = %q", got)
	}
}

func TestActivityNewestFirstAndPaged(t *testing.T) {
	d := openTemp(t)
	var ids []int64
	for i := 1; i <= 5; i++ {
		kind := "added"
		if i%2 == 0 {
			kind = "finished"
		}
		id, err := d.AddActivity(Activity{At: int64(i), Kind: kind, Hash: "h", Name: fmt.Sprint(i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	all, err := d.ListActivity(0, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 || all[0].ID != ids[4] || all[4].ID != ids[0] {
		t.Fatalf("not newest first: %+v", all)
	}
	page, _ := d.ListActivity(ids[3], 2, nil)
	if len(page) != 2 || page[0].ID != ids[2] || page[1].ID != ids[1] {
		t.Errorf("page = %+v", page)
	}
	fin, _ := d.ListActivity(0, 10, []string{"finished"})
	if len(fin) != 2 || fin[0].Kind != "finished" {
		t.Errorf("filtered = %+v", fin)
	}
	both, _ := d.ListActivity(0, 10, []string{"finished", "added"})
	if len(both) != 5 {
		t.Errorf("two kinds = %d rows", len(both))
	}
}

func TestAddActivityDefaultsAt(t *testing.T) {
	d := openTemp(t)
	before := time.Now().Unix()
	d.AddActivity(Activity{Kind: "added"})
	got, _ := d.ListActivity(0, 1, nil)
	if got[0].At < before {
		t.Errorf("At = %d, want >= %d", got[0].At, before)
	}
}

func TestListActivityLimitCapped(t *testing.T) {
	d := openTemp(t)
	d.bulkActivity(t, 600, nil)
	got, _ := d.ListActivity(0, 10000, nil)
	if len(got) != 500 {
		t.Errorf("len = %d, want 500", len(got))
	}
}

func (d *DB) bulkActivity(t *testing.T, n int, kinds []string) {
	t.Helper()
	if kinds == nil {
		kinds = []string{"added"}
	}
	tx, err := d.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO activity (at, kind, hash, name, detail) VALUES (?, ?, '', '', '')`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := stmt.Exec(i, kinds[i%len(kinds)]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestListActivityFastWith50000Rows(t *testing.T) {
	d := openTemp(t)
	// "error" is rare, so the filtered query must use the kind index.
	d.bulkActivity(t, 50000, []string{"added", "added", "added", "finished", "moved"})
	d.sql.Exec(`UPDATE activity SET kind = 'error' WHERE id % 1000 = 0`)

	for _, kinds := range [][]string{nil, {"error"}, {"finished", "moved"}} {
		start := time.Now()
		got, err := d.ListActivity(0, 50, kinds)
		el := time.Since(start)
		if err != nil || len(got) != 50 {
			t.Fatalf("kinds=%v len=%d err=%v", kinds, len(got), err)
		}
		if el > 50*time.Millisecond {
			t.Errorf("kinds=%v took %v, want < 50ms", kinds, el)
		}
	}
	// Deep page with a rare kind.
	start := time.Now()
	got, _ := d.ListActivity(25000, 50, []string{"error"})
	if len(got) != 24 {
		t.Errorf("deep page len = %d, want 24", len(got))
	}
	if el := time.Since(start); el > 50*time.Millisecond {
		t.Errorf("deep filtered page took %v", el)
	}
}

func TestAdded(t *testing.T) {
	d := openTemp(t)
	if ok, err := d.WasAdded("abc"); err != nil || ok {
		t.Fatalf("WasAdded before = %v %v", ok, err)
	}
	if err := d.MarkAdded("abc", 1); err != nil {
		t.Fatal(err)
	}
	if err := d.MarkAdded("abc", 2); err != nil { // idempotent
		t.Fatal(err)
	}
	if ok, _ := d.WasAdded("abc"); !ok {
		t.Error("WasAdded after = false")
	}
}

func TestProblemsUpsertKeepsFirstSince(t *testing.T) {
	d := openTemp(t)
	d.UpsertProblem(Problem{Kind: "stalled", Hash: "h1", Name: "a", Reason: "r1", Since: 100})
	d.UpsertProblem(Problem{Kind: "stalled", Hash: "h1", Name: "b", Reason: "r2", Since: 200})
	d.UpsertProblem(Problem{Kind: "disk_low", Hash: "", Name: "disk", Reason: "low", Since: 150})
	ps, err := d.OpenProblems()
	if err != nil || len(ps) != 2 {
		t.Fatalf("problems = %+v err=%v", ps, err)
	}
	var got Problem
	for _, p := range ps {
		if p.Kind == "stalled" {
			got = p
		}
	}
	if got.Since != 100 || got.Name != "b" || got.Reason != "r2" {
		t.Errorf("problem = %+v", got)
	}
	if err := d.ResolveProblem("stalled", "h1"); err != nil {
		t.Fatal(err)
	}
	ps, _ = d.OpenProblems()
	if len(ps) != 1 || ps[0].Kind != "disk_low" {
		t.Errorf("after resolve = %+v", ps)
	}
}

func TestUsersAndSessions(t *testing.T) {
	d := openTemp(t)
	if n, _ := d.UserCount(); n != 0 {
		t.Fatalf("count = %d", n)
	}
	id, err := d.CreateUser("Tala", "hash1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateUser("tala", "x"); err == nil {
		t.Error("duplicate name (different case) accepted")
	}
	uid, ph, ok, err := d.UserByName("TALA")
	if err != nil || !ok || uid != id || ph != "hash1" {
		t.Errorf("UserByName = %d %q %v %v", uid, ph, ok, err)
	}
	if _, _, ok, _ := d.UserByName("nobody"); ok {
		t.Error("found nonexistent user")
	}
	if err := d.SetPassword(id, "hash2"); err != nil {
		t.Fatal(err)
	}
	if _, ph, _, _ := d.UserByName("tala"); ph != "hash2" {
		t.Errorf("pass hash = %q", ph)
	}

	if err := d.CreateSession("tok", id, 1000); err != nil {
		t.Fatal(err)
	}
	if u, ok, err := d.SessionUser("tok", 999); err != nil || !ok || u != id {
		t.Errorf("live session = %d %v %v", u, ok, err)
	}
	if _, ok, _ := d.SessionUser("tok", 1000); ok {
		t.Error("expired session accepted")
	}
	if _, ok, _ := d.SessionUser("other", 1); ok {
		t.Error("unknown token accepted")
	}
	d.CreateSession("old", id, 10)
	d.CreateSession("keep", id, 5000)
	if err := d.DeleteExpiredSessions(1000); err != nil {
		t.Fatal(err)
	}
	var n int
	d.sql.QueryRow(`SELECT COUNT(*) FROM session`).Scan(&n)
	if n != 1 {
		t.Errorf("sessions left = %d, want 1", n)
	}
	if err := d.DeleteSession("keep"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.SessionUser("keep", 1); ok {
		t.Error("deleted session accepted")
	}
}

// onlyUnder fails if any file below root is outside want's directory or is
// not one of the database's own files.
func onlyUnder(t *testing.T, root, wantDir, base string) {
	t.Helper()
	found := false
	filepath.WalkDir(root, func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if filepath.Dir(p) != wantDir {
			t.Errorf("stray file %s", p)
		}
		if n := filepath.Base(p); n == base {
			found = true
		} else if n != base+"-wal" && n != base+"-shm" {
			t.Errorf("unexpected file %s", p)
		}
		return nil
	})
	if !found {
		t.Errorf("%s not created in %s", base, wantDir)
	}
}

func TestOpenRelativePath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	d, err := Open(filepath.Join("agos-data", "agos.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	wantDir, _ := filepath.EvalSymlinks(filepath.Join(root, "agos-data"))
	onlyUnder(t, mustEval(t, root), wantDir, "agos.db")
}

func TestOpenBareRelativeFileName(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	d, err := Open("agos.db")
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	onlyUnder(t, mustEval(t, root), mustEval(t, root), "agos.db")
}

func TestOpenPathWithSpecialCharacters(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "my data? #1")
	d, err := Open(filepath.Join(dir, "a b?c#d.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	onlyUnder(t, root, dir, "a b?c#d.db")
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestUserName(t *testing.T) {
	d := openTemp(t)
	id, _ := d.CreateUser("Tala", "h")
	if n, ok, err := d.UserName(id); err != nil || !ok || n != "Tala" {
		t.Errorf("UserName = %q %v %v", n, ok, err)
	}
	if _, ok, err := d.UserName(id + 1); err != nil || ok {
		t.Errorf("unknown id: %v %v", ok, err)
	}
}

func TestListAndDeleteSettings(t *testing.T) {
	d := openTemp(t)
	d.Set("moving:aaa", "1")
	d.Set("moving:bbb", "2")
	d.Set("mover.base", "/data")
	d.Set("movingx", "no") // no colon: not part of the prefix
	got, err := d.ListSettings("moving:")
	if err != nil || len(got) != 2 || got["moving:aaa"] != "1" || got["moving:bbb"] != "2" {
		t.Fatalf("ListSettings = %v, %v", got, err)
	}
	if err := d.DeleteSetting("moving:aaa"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := d.Get("moving:aaa"); ok {
		t.Error("setting survived DeleteSetting")
	}
	if err := d.DeleteSetting("never.set"); err != nil {
		t.Errorf("deleting a missing setting: %v", err)
	}
	if got, _ := d.ListSettings("moving:"); len(got) != 1 {
		t.Errorf("after delete: %v", got)
	}
	// % and _ are plain characters in a prefix.
	d.Set("a%b", "1")
	d.Set("axb", "2")
	if got, _ := d.ListSettings("a%"); len(got) != 1 {
		t.Errorf("wildcard prefix: %v", got)
	}
}

func TestActivitySinceIsInclusiveFiltersAndOldestFirst(t *testing.T) {
	d := openTemp(t)
	for _, a := range []Activity{
		{At: 10, Kind: "finished"}, {At: 20, Kind: "added"}, {At: 20, Kind: "labelled"}, {At: 30, Kind: "finished"},
	} {
		if _, err := d.AddActivity(a); err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.ActivitySince(20, []string{"added", "finished"})
	if err != nil || len(got) != 2 || got[0].At != 20 || got[1].At != 30 {
		t.Errorf("ActivitySince = %+v, %v", got, err)
	}
	if all, _ := d.ActivitySince(0, nil); len(all) != 4 {
		t.Errorf("no kinds: %d rows", len(all))
	}
}

func TestSetPasswordKeepingSessionEndsOnlyTheOthers(t *testing.T) {
	d := openTemp(t)
	a, _ := d.CreateUser("a", "old")
	b, _ := d.CreateUser("b", "bold")
	for _, s := range []struct {
		tok string
		u   int64
	}{{"keep", a}, {"other", a}, {"theirs", b}} {
		if err := d.CreateSession(s.tok, s.u, 1<<40); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SetPasswordKeepingSession(a, "new", "keep"); err != nil {
		t.Fatal(err)
	}
	if h, ok, _ := d.PasswordHash(a); !ok || h != "new" {
		t.Errorf("hash = %q", h)
	}
	for tok, want := range map[string]bool{"keep": true, "other": false, "theirs": true} {
		if _, ok, _ := d.SessionUser(tok, 1); ok != want {
			t.Errorf("session %s alive = %v, want %v", tok, ok, want)
		}
	}
}

func TestListActivityForOneTorrent(t *testing.T) {
	d := openTemp(t)
	var mine []int64
	for i := 1; i <= 6; i++ {
		hash, kind := "AAAA", "added"
		if i%2 == 0 {
			hash, kind = "BBBB", "finished"
		}
		id, err := d.AddActivity(Activity{At: int64(i), Kind: kind, Hash: hash})
		if err != nil {
			t.Fatal(err)
		}
		if hash == "BBBB" {
			mine = append(mine, id)
		}
	}
	got, err := d.ListActivityFor("BBBB", 0, 100, nil)
	if err != nil || len(got) != 3 {
		t.Fatalf("filter: %+v, %v", got, err)
	}
	for _, a := range got {
		if a.Hash != "BBBB" {
			t.Errorf("row of another torrent: %+v", a)
		}
	}
	page, _ := d.ListActivityFor("BBBB", mine[2], 1, nil)
	if len(page) != 1 || page[0].ID != mine[1] {
		t.Errorf("page = %+v, want id %d", page, mine[1])
	}
	if none, _ := d.ListActivityFor("BBBB", 0, 10, []string{"added"}); len(none) != 0 {
		t.Errorf("hash + kinds should find nothing: %+v", none)
	}
	if fin, _ := d.ListActivityFor("BBBB", 0, 10, []string{"finished", "added"}); len(fin) != 3 {
		t.Errorf("hash + kinds = %d rows, want 3", len(fin))
	}
	if none, err := d.ListActivityFor("CCCC", 0, 10, nil); err != nil || len(none) != 0 {
		t.Errorf("unknown hash: %+v, %v", none, err)
	}
}
