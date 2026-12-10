// ITZBINAR: the tools the window offers besides playing: cache backups, the game layer's
// versions (bin\larp.exe and the others beside it), mods, and the log.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// ------------------------------------------------------------------ cache backups

// Progress of a long copy, read by the window while it runs.
type Progress struct {
	Done  atomic.Int64
	Total atomic.Int64
}

type Backup struct {
	Name  string    `json:"name"`
	Files int       `json:"files"`
	MB    int       `json:"mb"`
	When  time.Time `json:"when"`
}

func (p paths) backupsDir() string { return filepath.Join(p.root, "backups") }

func ListBackups(dir string) []Backup {
	ents, _ := os.ReadDir(dir)
	var out []Backup
	for _, e := range ents {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "backup-") {
			continue
		}
		info, _ := e.Info()
		s := GetCacheStats(filepath.Join(dir, e.Name()))
		b := Backup{Name: e.Name(), Files: s.Files, MB: s.MB}
		if info != nil {
			b.When = info.ModTime()
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

// copyTree copies every file under src to dst, counting files into pr.
func copyTree(src, dst string, pr *Progress) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := copyFile(path, target); err != nil {
			return err
		}
		if pr != nil {
			pr.Done.Add(1)
		}
		return nil
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// BackupNow copies cache\ and data\ into backups\backup-<time>\. It checks the disk first.
func (p paths) BackupNow(pr *Progress, now time.Time) (string, error) {
	c, d := GetCacheStats(p.cache), GetCacheStats(p.data)
	if c.Files == 0 {
		return "", errors.New("the shader cache is empty: nothing to back up yet")
	}
	need := uint64(c.MB+d.MB+64) << 20
	if free := freeBytes(p.root); free > 0 && free < need {
		return "", fmt.Errorf("not enough disk space: %d MB needed, %d MB free", need>>20, free>>20)
	}
	pr.Done.Store(0)
	pr.Total.Store(int64(c.Files + d.Files))
	name := "backup-" + now.Format("20060102-150405")
	dst := filepath.Join(p.backupsDir(), name)
	if err := copyTree(p.cache, filepath.Join(dst, "cache"), pr); err != nil {
		return "", err
	}
	if d.Files > 0 {
		if err := copyTree(p.data, filepath.Join(dst, "data"), pr); err != nil {
			return "", err
		}
	}
	return name, nil
}

// RestoreBackup puts a backup's cache\ and data\ back. What is there now is first moved to
// backups\before-restore-<time>\, so a restore can itself be undone.
func (p paths) RestoreBackup(name string, pr *Progress, now time.Time) error {
	if !safeName(name) || !strings.HasPrefix(name, "backup-") {
		return errors.New("not a backup")
	}
	src := filepath.Join(p.backupsDir(), name)
	if st, err := os.Stat(filepath.Join(src, "cache")); err != nil || !st.IsDir() {
		return errors.New("this backup has no cache")
	}
	pr.Done.Store(0)
	pr.Total.Store(int64(GetCacheStats(src).Files))
	keep := filepath.Join(p.backupsDir(), "before-restore-"+now.Format("20060102-150405"))
	if err := os.MkdirAll(keep, 0o755); err != nil {
		return err
	}
	for _, part := range []string{"cache", "data"} {
		have := filepath.Join(p.root, part)
		if _, err := os.Stat(have); err == nil {
			if err := os.Rename(have, filepath.Join(keep, part)); err != nil {
				return fmt.Errorf("could not move the current %s aside: %v", part, err)
			}
		}
		from := filepath.Join(src, part)
		if _, err := os.Stat(from); err != nil {
			continue
		}
		if err := copyTree(from, have, pr); err != nil {
			return err
		}
	}
	return nil
}

// ------------------------------------------------------------------ game layer versions

type LarpExe struct {
	File     string    `json:"file"`
	Active   bool      `json:"active"`
	Kind     string    `json:"kind"` // itzbinar, original
	MB       float64   `json:"mb"`
	Modified time.Time `json:"modified"`
}

func exeKind(path string) string {
	if ExeHas(path, "ITZBINAR EDITION") {
		return "itzbinar"
	}
	return "original"
}

// ListLarpExes lists bin\KRD.exe (the one that runs) and every bin\KRD-*.exe beside it (and a
// larp.exe or larp-*.exe of before 5.2 that could not be renamed).
func ListLarpExes(bin string) []LarpExe {
	ents, _ := os.ReadDir(bin)
	var out []LarpExe
	for _, e := range ents {
		n := strings.ToLower(e.Name())
		layer := n == strings.ToLower(LayerExe) || strings.HasPrefix(n, strings.ToLower(LayerName)+"-") || n == legacyExe || strings.HasPrefix(n, "larp-")
		if e.IsDir() || !strings.HasSuffix(n, ".exe") || !layer {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(bin, e.Name())
		out = append(out, LarpExe{
			File: e.Name(), Active: n == strings.ToLower(LayerExe), Kind: exeKind(path),
			MB: float64(info.Size()) / (1 << 20), Modified: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].File < out[j].File
	})
	return out
}

// freeName is bin\KRD-<kind>.exe, or KRD-<kind>-2.exe and on if taken.
func freeName(bin, kind string) string {
	for i := 1; ; i++ {
		n := LayerName + "-" + kind + ".exe"
		if i > 1 {
			n = fmt.Sprintf("%s-%s-%d.exe", LayerName, kind, i)
		}
		if _, err := os.Stat(filepath.Join(bin, n)); errors.Is(err, os.ErrNotExist) {
			return n
		}
	}
}

// ActivateLarp makes bin\<file> the one that runs: the current KRD.exe is kept as
// KRD-<kind>.exe. Nothing is deleted.
func ActivateLarp(bin, file string) error {
	if !safeName(file) || !strings.HasSuffix(strings.ToLower(file), ".exe") {
		return errors.New("not a game layer file")
	}
	if strings.EqualFold(file, LayerExe) {
		return nil
	}
	chosen := filepath.Join(bin, file)
	if _, err := os.Stat(chosen); err != nil {
		return err
	}
	active := filepath.Join(bin, LayerExe)
	kept := ""
	if _, err := os.Stat(active); err == nil {
		kept = filepath.Join(bin, freeName(bin, exeKind(active)))
		if err := os.Rename(active, kept); err != nil {
			return err
		}
	}
	if err := os.Rename(chosen, active); err != nil {
		if kept != "" {
			_ = os.Rename(kept, active)
		}
		return err
	}
	return nil
}

// ------------------------------------------------------------------ mods

type Mod struct {
	Name    string  `json:"name"` // as it loads: name.dll / name.asi
	Enabled bool    `json:"enabled"`
	KB      float64 `json:"kb"`
}

const modOff = ".off"

// ListMods lists the .dll and .asi files in mods\ (the game layer loads them) and those
// turned off (.dll.off, .asi.off).
func ListMods(dir string) []Mod {
	ents, _ := os.ReadDir(dir)
	var out []Mod
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		enabled := true
		if strings.HasSuffix(strings.ToLower(n), modOff) {
			enabled = false
			n = n[:len(n)-len(modOff)]
		}
		ext := strings.ToLower(filepath.Ext(n))
		if ext != ".dll" && ext != ".asi" {
			continue
		}
		var kb float64
		if info, err := e.Info(); err == nil {
			kb = float64(info.Size()) / 1024
		}
		out = append(out, Mod{Name: n, Enabled: enabled, KB: kb})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// SetMod turns a mod on (name.dll) or off (name.dll.off).
func SetMod(dir, name string, on bool) error {
	ext := strings.ToLower(filepath.Ext(name))
	if !safeName(name) || (ext != ".dll" && ext != ".asi") {
		return errors.New("not a mod")
	}
	onPath, offPath := filepath.Join(dir, name), filepath.Join(dir, name+modOff)
	if on {
		return os.Rename(offPath, onPath)
	}
	return os.Rename(onPath, offPath)
}

// ------------------------------------------------------------------ log

// TailLines gives the file's last n lines (CRLF or LF).
func TailLines(path string, n int) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(StripANSI(string(b)), "\r\n", "\n"), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = DisplayLayer(l)
	}
	return lines
}

// safeName: a plain file name, nothing that climbs out of its folder.
func safeName(n string) bool {
	return n != "" && n == filepath.Base(n) && !strings.ContainsAny(n, `/\:`) && n != "." && n != ".."
}
