package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func touch(t *testing.T, path string, data string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBackupAndRestore(t *testing.T) {
	root := t.TempDir()
	p := newPaths(root)
	touch(t, filepath.Join(p.cache, "pipelines", "a"), "A")
	touch(t, filepath.Join(p.cache, "b"), "B")
	touch(t, filepath.Join(p.data, "save.json"), "S")
	var pr Progress
	if _, err := (newPaths(t.TempDir())).BackupNow(&pr, time.Now()); err == nil {
		t.Fatal("backup of an empty cache")
	}
	name, err := p.BackupNow(&pr, time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC))
	if err != nil || name != "backup-20261208-100000" || pr.Done.Load() != 3 || pr.Total.Load() != 3 {
		t.Fatal(name, err, pr.Done.Load(), pr.Total.Load())
	}
	bs := ListBackups(p.backupsDir())
	if len(bs) != 1 || bs[0].Files != 3 {
		t.Fatalf("%+v", bs)
	}
	// The cache changes, then the backup comes back; what was there is kept aside.
	touch(t, filepath.Join(p.cache, "b"), "changed")
	touch(t, filepath.Join(p.cache, "new"), "N")
	if err := p.RestoreBackup(name, &pr, time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(p.cache, "b")); string(b) != "B" {
		t.Fatal("restored b:", string(b))
	}
	if _, err := os.Stat(filepath.Join(p.cache, "new")); err == nil {
		t.Fatal("new file survived the restore")
	}
	if b, _ := os.ReadFile(filepath.Join(p.backupsDir(), "before-restore-20261208-110000", "cache", "b")); string(b) != "changed" {
		t.Fatal("the cache before the restore was not kept")
	}
	for _, bad := range []string{"../x", "before-restore-1", "", "backup-..\\.."} {
		if err := p.RestoreBackup(bad, &pr, time.Now()); err == nil {
			t.Errorf("restored %q", bad)
		}
	}
}

func TestLarpExes(t *testing.T) {
	bin := t.TempDir()
	touch(t, filepath.Join(bin, "KRD.exe"), "plain larp")
	touch(t, filepath.Join(bin, "KRD-new.exe"), "xx ITZBINAR EDITION xx")
	touch(t, filepath.Join(bin, "other.exe"), "x")
	l := ListLarpExes(bin)
	if len(l) != 2 || !l[0].Active || l[0].Kind != "original" || l[1].Kind != "itzbinar" {
		t.Fatalf("%+v", l)
	}
	if err := ActivateLarp(bin, "KRD-new.exe"); err != nil {
		t.Fatal(err)
	}
	if exeKind(filepath.Join(bin, "KRD.exe")) != "itzbinar" || exeKind(filepath.Join(bin, "KRD-original.exe")) != "original" {
		t.Fatal("swap")
	}
	// And back: the itzbinar one is kept as KRD-itzbinar.exe.
	if err := ActivateLarp(bin, "KRD-original.exe"); err != nil {
		t.Fatal(err)
	}
	if exeKind(filepath.Join(bin, "KRD.exe")) != "original" || exeKind(filepath.Join(bin, "KRD-itzbinar.exe")) != "itzbinar" {
		t.Fatal("swap back")
	}
	for _, bad := range []string{"../KRD.exe", "x.txt", "missing.exe"} {
		if err := ActivateLarp(bin, bad); err == nil {
			t.Errorf("activated %q", bad)
		}
	}
	if ActivateLarp(bin, "KRD.exe") != nil {
		t.Fatal("KRD.exe itself")
	}
}

func TestLayerNameMigratesAndShows(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	os.MkdirAll(bin, 0o755)
	touch(t, filepath.Join(bin, "larp.exe"), "xx ITZBINAR EDITION xx")
	touch(t, filepath.Join(bin, "larp-original.exe"), "plain")
	touch(t, filepath.Join(bin, "KRD-itzbinar.exe"), "kept")
	touch(t, filepath.Join(bin, "larp-itzbinar.exe"), "older") // its new name is taken: left alone
	touch(t, filepath.Join(bin, "D3D12Core.dll"), "x")
	done := MigrateLayerName(bin)
	if len(done) != 2 || !fileExists(filepath.Join(bin, "KRD.exe")) || !fileExists(filepath.Join(bin, "KRD-original.exe")) ||
		fileExists(filepath.Join(bin, "larp.exe")) || !fileExists(filepath.Join(bin, "larp-itzbinar.exe")) {
		t.Fatal(done)
	}
	if b, _ := os.ReadFile(filepath.Join(bin, "KRD-itzbinar.exe")); string(b) != "kept" {
		t.Fatal("replaced one")
	}
	if len(MigrateLayerName(bin)) != 0 {
		t.Fatal("twice")
	}
	if r, err := FindRoot(root); err != nil || r != root {
		t.Fatal(r, err)
	}
	for in, want := range map[string]string{
		"ERROR larp_gpu::host: larp: host GPU failure (larp.exe nv-profile)": "ERROR krd_gpu::host: KRD: host GPU failure (KRD.exe nv-profile)",
		"LarpCity (github.com/larpcity/larp): larp build abc":                "KRD (github.com/larpcity/larp): KRD build abc",
		"set LARP_D3D12_DRED=1 and LARP_FORESIGHT=1; Larp_Pipeline_Blobs ok": "set LARP_D3D12_DRED=1 and LARP_FORESIGHT=1; Larp_Pipeline_Blobs ok",
		"LARPCITY SETTINGS, larpplus stays":                                  "KRD SETTINGS, larpplus stays",
	} {
		if got := DisplayLayer(in); got != want {
			t.Errorf("DisplayLayer(%q) = %q", in, got)
		}
	}
}

func TestMods(t *testing.T) {
	dir := t.TempDir()
	touch(t, filepath.Join(dir, "Menu.asi"), "x")
	touch(t, filepath.Join(dir, "hook.dll.off"), "y")
	touch(t, filepath.Join(dir, "readme.txt"), "z")
	m := ListMods(dir)
	if len(m) != 2 || m[0].Name != "hook.dll" || m[0].Enabled || m[1].Name != "Menu.asi" || !m[1].Enabled {
		t.Fatalf("%+v", m)
	}
	if SetMod(dir, "hook.dll", true) != nil || SetMod(dir, "Menu.asi", false) != nil {
		t.Fatal("toggle")
	}
	m = ListMods(dir)
	if !m[0].Enabled || m[1].Enabled {
		t.Fatalf("%+v", m)
	}
	if SetMod(dir, "../evil.dll", true) == nil || SetMod(dir, "readme.txt", true) == nil {
		t.Fatal("unsafe mod name taken")
	}
}

func TestSessionsAndTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	for i := 0; i < SessionsKept+5; i++ {
		if err := AppendSession(path, SessionResult{Minutes: i}); err != nil {
			t.Fatal(err)
		}
	}
	s := LoadSessions(path)
	if len(s) != SessionsKept || s[0].Minutes != 5 || s[len(s)-1].Minutes != SessionsKept+4 {
		t.Fatalf("%d %d", len(s), s[0].Minutes)
	}
	log := filepath.Join(t.TempDir(), "play.log")
	touch(t, log, "a\r\nb\r\nc\r\n")
	if got := TailLines(log, 2); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatal(got)
	}
}
