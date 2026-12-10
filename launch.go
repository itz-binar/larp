// ITZBINAR: one way to start the game, for the console and the window alike.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Launch is everything one start of the game is set up with, before larp.exe runs.
type Launch struct {
	Title     string `json:"title"`
	Console   string `json:"console"`
	HeapToS   bool   `json:"heapToS"`
	FPS       string `json:"fps"`
	Budget    string `json:"budget"`
	HeapGuard bool   `json:"heapGuard"`
	KeepDrawn string `json:"keepDrawn"`
	KeepWhy   string `json:"keepWhy"`
	Evict     string `json:"evict"`
	HotStart  string `json:"hotStart"`
	Foresight string `json:"foresight"`
	// GameSettings is the recipe game_settings picked (its summary); GameSettingsNew: written now.
	GameSettings    string `json:"gameSettings"`
	GameSettingsNew bool   `json:"gameSettingsNew"`
	HeapMiB         int    `json:"heapMiB"`
	Theme           string `json:"theme"`
	Before          CacheStats
	DriverNote      bool   `json:"driverNote"`
	OldDriver       string `json:"oldDriver"`
	NewDriver       string `json:"newDriver"`
	HeapLostMin     int    `json:"heapLostMin"`
	NvHint          bool   `json:"nvHint"`
	Log             string `json:"log"`

	hw  Hardware
	pr  Profile
	cmd *exec.Cmd
}

// SessionResult is what one run of the game left: kept in data\itzbinar-sessions.json.
type SessionResult struct {
	Start      time.Time `json:"start"`
	Minutes    int       `json:"minutes"`
	Code       int       `json:"code"`
	CodeText   string    `json:"codeText"`
	Console    string    `json:"console"`
	FPS        string    `json:"fps"`
	Budget     string    `json:"budget"`
	Added      int       `json:"added"`
	Files      int       `json:"files"`
	MB         int       `json:"mb"`
	DeviceLost bool      `json:"deviceLost"`
	Cut        int       `json:"cut"`
	HeapLost   int       `json:"heapLostMin"`
	Preloaded  bool      `json:"quitAfterPreload"`
	Waits      int       `json:"waits"`
	Evict      string    `json:"evict"`
	Foresight  int       `json:"foresight,omitempty"`
}

// planLaunch works out the settings for a start and prepares larp.exe, without starting it.
// interactive: the game folder may be asked for (console); else it must be saved or found.
func (p paths) planLaunch(console string, intro, interactive bool) (*Launch, error) {
	opt, err := p.options()
	if err != nil {
		return nil, err
	}
	hw := detectHardware()
	pr := PickProfile(hw)
	st := MigrateState(p.state)
	var game string
	if interactive {
		game, err = p.gameDir(false)
	} else {
		game, err = p.knownGameDir()
	}
	if err != nil {
		return nil, err
	}
	l := &Launch{Title: filepath.Join(game, TitleExe), hw: hw, pr: pr}
	l.HeapMiB = p.heapMiB()
	autoConsole := console == "" || console == "auto"
	if autoConsole {
		console = opt.Console
	}
	if console == "auto" {
		console = pr.Console
	}
	// No-admin stability: a 512 MiB heap that has already been lost fills slower as a Series S.
	// Only for PLAY (auto), never a forced choice.
	l.Console, l.HeapToS = StabilityConsole(console, autoConsole && opt.Console == "auto", l.HeapMiB, st.HeapLostMin)
	l.FPS = opt.FrameRate
	if l.FPS == "auto" {
		l.FPS = pr.FrameRate
	}
	cut := st.BudgetCut
	if l.HeapMiB > 0 && l.HeapMiB < 1024 {
		cut = 0 // a crash at the 512 MiB shader heap is the heap's, not the textures'
	}
	l.Budget = StreamBudget(hw, l.Console, opt.StreamBudget, cut)
	l.Budget, l.HeapGuard = HeapSafeBudget(l.Budget, opt.StreamBudget, l.HeapMiB)
	intro = intro || opt.Intro == "on"
	l.KeepDrawn, l.KeepWhy = KeepDrawnEnv(opt.KeepDrawn, l.HeapMiB)
	l.Evict = EvictEnv(opt.Evict, l.HeapMiB, ExeHas(p.exe, "LARP_EVICT_PIPELINES"), ExeHas(p.exe, "ITZBINAR SMART LRU"), st.EvictCeilingNow())
	if t, ok := Themes[opt.OverlayTheme]; ok {
		l.Theme = t.Name
	}

	l.DriverNote = st.Driver != "" && hw.Driver != "" && st.Driver != hw.Driver
	l.OldDriver, l.NewDriver = st.Driver, hw.Driver
	st.Driver, st.GPU = hw.Driver, hw.GPU
	// The game's own picture options for this PC, written once per recipe (F10 is the player's after).
	sw, sh := screenSize()
	if r, ok := PickGameSettings(opt.GameSettings, hw, sw, sh); ok {
		l.GameSettings = r.Summary()
		if st.GameSettings != r.Signature() {
			if err := WriteGameSettings(GameSettingsPath(p.data), r); err == nil {
				st.GameSettings, l.GameSettingsNew = r.Signature(), true
			}
		}
	}
	_ = SaveState(p.state, st)
	l.HeapLostMin = st.HeapLostMin
	l.NvHint = hw.Vendor() == "nvidia" && st.NvHeap == 0 && (l.HeapMiB == 0 || l.HeapMiB < 1024)

	for _, d := range []string{p.cache, p.data, p.logs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	l.Before = GetCacheStats(p.cache)
	l.Log = filepath.Join(p.logs, "play.log")

	cmd := command(p.exe, LarpArgs(l.Title, l.Console, l.Budget, intro)...)
	cmd.Dir = p.root
	// Keeping every graphics pipeline resident fills a 512 MiB heap: only with a raised one.
	keepAll := hw.RAMGB >= 60 && !(l.HeapMiB > 0 && l.HeapMiB < 1024)
	cmd.Env = append(LarpEnv(os.Environ(), p.root, l.FPS, keepAll), OverlayEnv(opt, ExeHas(p.exe, "ITZBINAR EDITION"))...)
	if l.KeepDrawn != "" {
		cmd.Env = append(cmd.Env, "LARP_KEEP_DRAWN_PIPELINES="+l.KeepDrawn)
	}
	if l.Evict != "" {
		cmd.Env = append(cmd.Env, "LARP_EVICT_PIPELINES="+l.Evict)
	}
	cmd.Env = append(cmd.Env, DisplayEnv(opt)...)
	if l.HotStart = HotStartEnv(opt.HotStart, l.HeapMiB, ExeHas(p.exe, "LARP_HOT_PIPELINES"), l.Evict, st.EvictCeilingNow()); l.HotStart != "" {
		cmd.Env = append(cmd.Env, "LARP_HOT_PIPELINES="+l.HotStart)
	}
	if l.Foresight = ForesightEnv(opt.Foresight, ExeHas(p.exe, "LARP_FORESIGHT"), l.Evict, l.HeapMiB); l.Foresight != "" {
		cmd.Env = append(cmd.Env, "LARP_FORESIGHT="+l.Foresight)
	}
	if opt.TextProbe == "on" && ExeHas(p.exe, "LARP_TEXT_PROBE") {
		cmd.Env = append(cmd.Env, "LARP_TEXT_PROBE="+filepath.Join(p.logs, "text-probe"))
	}
	if opt.Analysis == "on" {
		cmd.Env = append(cmd.Env, "LARP_CARD_TIMES=1")
	}
	if v := PlayThreadsEnv(opt.PlayThreads, ExeHas(p.exe, "LARP_PIPELINE_PLAY_THREADS")); v != "" {
		cmd.Env = append(cmd.Env, "LARP_PIPELINE_PLAY_THREADS="+v)
	}
	l.cmd = cmd
	return l, nil
}

// knownGameDir is the saved game folder, else one found on the drives; never asks.
func (p paths) knownGameDir() (string, error) {
	if IsGameDir(gameDirArg) {
		return gameDirArg, nil
	}
	if d := ReadGameDirFile(p.gameFile); IsGameDir(d) {
		return d, nil
	}
	if d := FindGame(fixedDrives(), 3); d != "" {
		_ = os.WriteFile(p.gameFile, []byte(d+"\r\n"), 0o644)
		return d, nil
	}
	return "", errNoGame
}

var errNoGame = fmt.Errorf("the game folder (with %s) was not found: choose it", TitleExe)

// setGameDir saves a folder the player chose, if it holds the game.
func (p paths) setGameDir(d string) error {
	if !IsGameDir(d) {
		return fmt.Errorf("no %s in %q", TitleExe, d)
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	return os.WriteFile(p.gameFile, []byte(d+"\r\n"), 0o644)
}

// runLaunch starts larp.exe, waits for it, reads what it left and keeps the session.
// started is called once it runs (with its start time); stdin is passed on (nil: none).
func (p paths) runLaunch(l *Launch, stdin io.Reader, started func(time.Time)) (SessionResult, error) {
	res := SessionResult{Console: l.Console, FPS: l.FPS, Budget: l.Budget, Evict: l.Evict}
	out, err := os.Create(l.Log)
	if err != nil {
		return res, err
	}
	errLog := l.Log + ".err"
	errOut, err := os.Create(errLog)
	if err != nil {
		out.Close()
		return res, err
	}
	l.cmd.Stdin = stdin
	l.cmd.Stdout, l.cmd.Stderr = out, errOut
	t0 := time.Now()
	if err := l.cmd.Start(); err != nil {
		out.Close()
		errOut.Close()
		os.Remove(errLog)
		return res, fmt.Errorf("KRD.exe did not start: %v", err)
	}
	if started != nil {
		started(t0)
	}
	runErr := l.cmd.Wait()
	out.Close()
	errOut.Close()
	if b, e := os.ReadFile(errLog); e == nil {
		if f, e := os.OpenFile(l.Log, os.O_APPEND|os.O_WRONLY, 0o644); e == nil {
			f.Write(b)
			f.Close()
		}
		os.Remove(errLog)
	}
	if l.cmd.ProcessState != nil {
		res.Code = l.cmd.ProcessState.ExitCode()
	} else if runErr != nil {
		return res, fmt.Errorf("KRD.exe did not start: %v", runErr)
	}
	res.Start = t0
	res.Minutes = int(time.Since(t0).Minutes())
	res.CodeText = ExitText(res.Code)
	after := GetCacheStats(p.cache)
	res.Added = max(0, after.Files-l.Before.Files)
	res.Files, res.MB = after.Files, after.MB
	st := LoadState(p.state)
	if b, e := os.ReadFile(l.Log); e == nil {
		r := ReadRunLog(string(b))
		if u := uint32(res.Code); u == 0x887A0005 || u == 0x887A0006 {
			r.DeviceLost = true
		}
		heap512 := l.HeapMiB > 0 && l.HeapMiB < 1024
		if !heap512 {
			// Only a crash the shader heap does not explain makes the textures' budget smaller.
			st.BudgetCut = NextCut(st.BudgetCut, r)
		}
		if r.DeviceLost && heap512 {
			st.HeapLostMin = RecordHeapLoss(st.HeapLostMin, res.Minutes)
			st.HeapLostPipes = RecordHeapPipes(st.HeapLostPipes, r.Resident)
		}
		if heap512 {
			st.LearnHeap(r.DeviceLost, r.Resident, res.Minutes)
		}
		res.Foresight = r.Foresight
		_ = SaveState(p.state, st)
		res.DeviceLost, res.Waits, res.Preloaded = r.DeviceLost, r.Waits, QuitAfterPreload(string(b))
	}
	res.Cut, res.HeapLost = st.BudgetCut, st.HeapLostMin
	_ = AppendSession(filepath.Join(p.data, "itzbinar-sessions.json"), res)
	return res, nil
}

// SessionsKept is how many sessions the history keeps.
const SessionsKept = 200

func LoadSessions(path string) []SessionResult {
	var s []SessionResult
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// AppendSession adds a session to the history, keeping the last SessionsKept.
func AppendSession(path string, r SessionResult) error {
	s := append(LoadSessions(path), r)
	if len(s) > SessionsKept {
		s = s[len(s)-SessionsKept:]
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", " ")
	return os.WriteFile(path, b, 0o644)
}
