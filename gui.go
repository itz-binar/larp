// ITZBINAR: what the window asks the launcher for (the window itself is native_windows.go: drawn
// by the launcher, no HTML); the game itself starts as from the console.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed res/ITZBINAR.ico
var appIcon []byte

// gui is the window's state on the launcher's side.
type gui struct {
	p     paths
	mu    sync.Mutex
	run   *runState
	last  *SessionResult
	op    *opState
	quit  chan struct{}
	start time.Time
}

type runState struct {
	Console string     `json:"console"`
	FPS     string     `json:"fps"`
	Budget  string     `json:"budget"`
	Evict   string     `json:"evict"`
	Hot     string     `json:"hot"`
	Start   time.Time  `json:"start"`
	Phase   string     `json:"phase"` // loading, ingame
	Before  CacheStats `json:"before"`
	Files   int        `json:"files"`
	log     string
	off     int64
	launch  *Launch
}

type opState struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Err     string `json:"err,omitempty"`
	Result  string `json:"result,omitempty"`
	Done    int64  `json:"done"`
	Total   int64  `json:"total"`
	pr      *Progress
}

func (g *gui) api(name string, in map[string]any) (any, error) {
	p := g.p
	switch name {
	case "state":
		return g.state(), nil
	case "play":
		return nil, g.play(str(in, "console"))
	case "stop":
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.run == nil || g.run.launch == nil || g.run.launch.cmd.Process == nil {
			return nil, errors.New("the game is not running")
		}
		return nil, g.run.launch.cmd.Process.Kill()
	case "pickGame":
		d := pickFolder("Choose the game folder (the one with " + TitleExe + ")")
		if d == "" {
			return map[string]string{"dir": ""}, nil
		}
		if err := p.setGameDir(d); err != nil {
			return nil, err
		}
		return map[string]string{"dir": d}, nil
	case "findGame":
		d, err := p.knownGameDir()
		if err != nil {
			return nil, err
		}
		return map[string]string{"dir": d}, nil
	case "setOption":
		return nil, p.setOption(str(in, "key"), str(in, "value"))
	case "resetLearned":
		st := LoadState(p.state)
		st.BudgetCut, st.HeapLostMin, st.HeapLostPipes = 0, 0, 0
		st.LostPipes, st.EvictHeal, st.CleanRuns = nil, 0, 0
		return nil, SaveState(p.state, st)
	case "backup":
		return nil, g.long("backup", func(pr *Progress) (string, error) { return p.BackupNow(pr, time.Now()) })
	case "restore":
		n := str(in, "name")
		return nil, g.long("restore", func(pr *Progress) (string, error) { return n, p.RestoreBackup(n, pr, time.Now()) })
	case "activateLarp":
		if g.running() {
			return nil, errors.New("close the game first")
		}
		heapCache = struct {
			once sync.Once
			mib  int
		}{}
		return nil, ActivateLarp(p.bin, str(in, "file"))
	case "mod":
		if g.running() {
			return nil, errors.New("close the game first")
		}
		on, _ := in["on"].(bool)
		return nil, SetMod(filepath.Join(p.root, "mods"), str(in, "name"), on)
	case "zipLogs":
		return nil, g.long("zipLogs", func(*Progress) (string, error) {
			out, err := runCapture(p.exe, p.root, "zip-logs")
			openShell(p.logs)
			return out, err
		})
	case "scan":
		return nil, g.long("scan", func(*Progress) (string, error) { return p.scanText() })
	case "nvfix":
		return nil, g.long("nvfix", func(*Progress) (string, error) { return p.nvfixText() })
	case "open":
		dirs := map[string]string{"root": p.root, "logs": p.logs, "cache": p.cache, "mods": filepath.Join(p.root, "mods"), "backups": p.backupsDir(), "bin": p.bin}
		d, ok := dirs[str(in, "what")]
		if !ok {
			return nil, errors.New("unknown folder")
		}
		_ = os.MkdirAll(d, 0o755)
		openShell(d)
		return nil, nil
	case "openUrl":
		u := str(in, "url")
		for _, ok := range allowedLinks {
			if u == ok {
				openShell(u)
				return nil, nil
			}
		}
		return nil, errors.New("not an allowed link")
	case "log":
		return map[string]any{"lines": TailLines(filepath.Join(p.logs, "play.log"), 400)}, nil
	case "quit":
		if g.running() {
			return nil, errors.New("close the game first")
		}
		go func() { time.Sleep(300 * time.Millisecond); close(g.quit) }()
		return nil, nil
	}
	return nil, fmt.Errorf("unknown request %q", name)
}

// The only outside pages the window may open.
var allowedLinks = []string{
	"https://t.me/itz_binar01",
	"https://www.tiktok.com/@itz._.binar",
	"https://github.com/larpcity/larp",
	"https://github.com/itz-binar/larp",
	"https://www.gnu.org/licenses/gpl-3.0.html",
}

func (g *gui) running() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.run != nil
}

// long runs one tool at a time in the background; the page follows it in state().
func (g *gui) long(name string, f func(*Progress) (string, error)) error {
	g.mu.Lock()
	if g.op != nil && g.op.Running {
		g.mu.Unlock()
		return fmt.Errorf("%s is still running", g.op.Name)
	}
	if (name == "backup" || name == "restore") && g.run != nil {
		g.mu.Unlock()
		return errors.New("close the game first")
	}
	op := &opState{Name: name, Running: true, pr: &Progress{}}
	g.op = op
	g.mu.Unlock()
	go func() {
		res, err := f(op.pr)
		g.mu.Lock()
		defer g.mu.Unlock()
		op.Running, op.Result = false, res
		if err != nil {
			op.Err = err.Error()
		}
	}()
	return nil
}

func (g *gui) play(console string) error {
	if console != "auto" && console != "series-x" && console != "series-s" {
		console = "auto"
	}
	g.mu.Lock()
	if g.run != nil {
		g.mu.Unlock()
		return errors.New("the game is already running")
	}
	if g.op != nil && g.op.Running && (g.op.Name == "backup" || g.op.Name == "restore") {
		g.mu.Unlock()
		return errors.New("wait for the backup to finish")
	}
	g.mu.Unlock()
	l, err := g.p.planLaunch(console, false, false)
	if err != nil {
		return err
	}
	rs := &runState{Console: l.Console, FPS: l.FPS, Budget: l.Budget, Evict: l.Evict, Hot: l.HotStart, Phase: "loading",
		Before: l.Before, Files: l.Before.Files, log: l.Log, launch: l}
	g.mu.Lock()
	g.run = rs
	g.mu.Unlock()
	go func() {
		res, err := g.p.runLaunch(l, nil, func(t0 time.Time) {
			g.mu.Lock()
			rs.Start = t0
			g.mu.Unlock()
		})
		g.mu.Lock()
		defer g.mu.Unlock()
		g.run = nil
		if err != nil {
			res.CodeText = err.Error()
			res.Code = -1
		}
		g.last = &res
	}()
	go g.follow(rs)
	return nil
}

// follow reads larp's log while the game runs: the phase, and the cache now and then.
func (g *gui) follow(rs *runState) {
	for tick := 0; ; tick++ {
		time.Sleep(2 * time.Second)
		g.mu.Lock()
		if g.run != rs {
			g.mu.Unlock()
			return
		}
		g.mu.Unlock()
		phase := ""
		if f, err := os.Open(rs.log); err == nil {
			if st, e := f.Stat(); e == nil && st.Size() > rs.off {
				buf := make([]byte, st.Size()-rs.off)
				n, _ := f.ReadAt(buf, rs.off)
				rs.off += int64(n)
				t := string(buf[:n])
				if strings.Contains(t, "the title gets its input") || strings.Contains(t, "host pipelines: all made") {
					phase = "ingame"
				}
			}
			f.Close()
		}
		files := -1
		if tick%3 == 0 {
			files = GetCacheStats(g.p.cache).Files
		}
		g.mu.Lock()
		if phase != "" {
			rs.Phase = phase
		}
		if files >= 0 {
			rs.Files = files
		}
		g.mu.Unlock()
	}
}

// setOption writes one options.ini key, checked like the file itself.
func (p paths) setOption(key, value string) error {
	b, err := os.ReadFile(p.ini)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	text := string(b)
	if text == "" {
		text = strings.ReplaceAll(DefaultOptionsIni, "\n", "\r\n")
	}
	text = SetOption(text, strings.ToLower(strings.TrimSpace(key)), strings.ToLower(strings.TrimSpace(value)))
	if _, err := ParseOptions(text); err != nil {
		return err
	}
	return os.WriteFile(p.ini, []byte(text), 0o644)
}

func (g *gui) state() map[string]any {
	p := g.p
	hw := detectHardware()
	pr := PickProfile(hw)
	opt, optErr := p.options()
	st := MigrateState(p.state)
	game := ReadGameDirFile(p.gameFile)
	if !IsGameDir(game) {
		game = ""
	}
	heap := p.heapMiB()
	sessions := LoadSessions(filepath.Join(p.data, "itzbinar-sessions.json"))
	if len(sessions) > 40 {
		sessions = sessions[len(sessions)-40:]
	}
	out := map[string]any{
		"version": Version, "brand": "ITZBINAR",
		"hw": map[string]any{"gpu": hw.GPU, "vramGB": hw.VramGB(), "driver": hw.Driver, "cpu": strings.TrimSpace(hw.CPU),
			"threads": hw.Threads, "ramGB": hw.RAMGB, "vendor": hw.Vendor()},
		"tier": pr.Tier, "recConsole": pr.Console, "recFps": pr.FrameRate,
		"heap": heap, "game": game, "cache": GetCacheStats(p.cache),
		"options": opt, "learned": map[string]int{"budgetCut": st.BudgetCut, "heapLostMin": st.HeapLostMin, "heapLostPipes": st.HeapLostPipes, "evictCeiling": st.EvictCeilingNow(), "cleanRuns": st.CleanRuns, "nvHeap": st.NvHeap},
		"features": map[string]bool{"evict": ExeHas(p.exe, "LARP_EVICT_PIPELINES"), "smart": ExeHas(p.exe, "ITZBINAR SMART LRU"), "hot": ExeHas(p.exe, "LARP_HOT_PIPELINES"), "foresight": ExeHas(p.exe, "LARP_FORESIGHT"), "itzbinarExe": ExeHas(p.exe, "ITZBINAR EDITION")},
		"larp":     ListLarpExes(p.bin), "mods": ListMods(filepath.Join(p.root, "mods")),
		"backups": ListBackups(p.backupsDir()), "sessions": sessions, "themes": ThemeNames,
		"freeMB": freeBytes(p.root) >> 20,
	}
	if optErr != nil {
		out["optionsError"] = optErr.Error()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.run != nil {
		out["running"] = g.run
	}
	if g.last != nil {
		out["last"] = g.last
	}
	if g.op != nil {
		g.op.Done, g.op.Total = g.op.pr.Done.Load(), g.op.pr.Total.Load()
		out["op"] = g.op
	}
	return out
}

// runCapture runs larp.exe with args and gives what it wrote.
func runCapture(exe, dir string, args ...string) (string, error) {
	cmd := execCommand(exe, args...)
	cmd.Dir = dir
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// scanText: larp.exe shader-info over every shaders.rpf, its summary as text.
func (p paths) scanText() (string, error) {
	game, err := p.knownGameDir()
	if err != nil {
		return "", err
	}
	files := FindShaderArchives(game)
	if len(files) == 0 {
		return "", fmt.Errorf("no shaders.rpf in %s", game)
	}
	var sb strings.Builder
	for _, f := range files {
		out, _ := runCapture(p.exe, p.root, "shader-info", f)
		fmt.Fprintf(&sb, "%s\n%s\n", f, strings.TrimSpace(out))
	}
	_ = os.MkdirAll(p.logs, 0o755)
	_ = os.WriteFile(filepath.Join(p.logs, "shader-scan.log"), []byte(sb.String()), 0o644)
	return sb.String(), nil
}

// nvfixText: the NVIDIA shader heap raised to 2048 MB, as administrator (Windows asks).
func (p paths) nvfixText() (string, error) {
	_ = os.MkdirAll(p.logs, 0o755)
	logPath := filepath.Join(p.logs, "nv-profile.log")
	_ = os.Remove(logPath)
	self, _ := os.Executable()
	code, err := runElevated(self, `--elevated-nv-profile "`+logPath+`"`, p.root)
	b, _ := os.ReadFile(logPath)
	text := strings.TrimSpace(string(b))
	if err != nil {
		return text, fmt.Errorf("administrator rights were not given (%v)", err)
	}
	if code != 0 {
		return text, fmt.Errorf("the change ended with %d", code)
	}
	st := LoadState(p.state)
	st.NvHeap = 2048
	_ = SaveState(p.state, st)
	heapCache = struct {
		once sync.Once
		mib  int
	}{}
	return text, nil
}

var execCommand = command

func str(in map[string]any, k string) string {
	if v, ok := in[k].(string); ok {
		return v
	}
	return ""
}
