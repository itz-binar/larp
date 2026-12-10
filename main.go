// ITZBINAR - by itzbinar. Telegram: itz_binar01  TikTok: itz._.binar
// A launcher for larp (https://github.com/gamingwithhomie/larp), GPL-3.0-or-later.
// Does every job of configure.cmd, series-x.cmd, series-s.cmd, the Defender .bat and their
// PowerShell scripts in one program, without cmd.exe or PowerShell.
//
//	ITZBINAR.exe                the window (ITZBINAR.exe --console: the menu)
//	ITZBINAR.exe --auto        play at once with the settings picked for this PC
//	ITZBINAR.exe --series-x    play at once as an Xbox Series X
//	ITZBINAR.exe --series-s    play at once as an Xbox Series S
//	  --intro                   keep the game's intro video
//	  --game-dir <folder>       the game's folder (the one holding game_scarlett_master.exe)
package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ------------------------------------------------------------------ the package's folder

type paths struct {
	root, bin, exe, cache, data, logs, gameFile, ini, state string
}

func newPaths(root string) paths {
	bin := filepath.Join(root, "bin")
	state := filepath.Join(root, "data", "itzbinar-state.json")
	if old := filepath.Join(root, "data", "larp-plus.json"); fileExists(old) && !fileExists(state) {
		_ = os.Rename(old, state) // keep what was learned under the old name
	}
	MigrateLayerName(bin) // bin\larp.exe of before 5.2 becomes bin\KRD.exe
	return paths{
		root: root, bin: bin, exe: filepath.Join(bin, LayerExe),
		cache: filepath.Join(root, "cache"), data: filepath.Join(root, "data"), logs: filepath.Join(root, "logs"),
		gameFile: filepath.Join(root, "game-dir.txt"), ini: filepath.Join(root, "options.ini"),
		state: state,
	}
}

func (p paths) options() (Options, error) {
	b, err := os.ReadFile(p.ini)
	if os.IsNotExist(err) {
		_ = os.WriteFile(p.ini, []byte(strings.ReplaceAll(DefaultOptionsIni, "\n", "\r\n")), 0o644)
		return DefaultOptions(), nil
	}
	if err != nil {
		return DefaultOptions(), err
	}
	return ParseOptions(string(b))
}

// ------------------------------------------------------------------ game folder

var gameDirArg string

func (p paths) gameDir(choose bool) (string, error) {
	d := ""
	switch {
	case !choose && IsGameDir(gameDirArg):
		d = gameDirArg
	case !choose:
		d = ReadGameDirFile(p.gameFile)
		if d != "" && !IsGameDir(d) {
			say(cYellow, "    The saved folder no longer has the game: "+d)
			d = ""
		}
	}
	if d == "" && !choose {
		say(cGray, "    Looking for the game on every drive...")
		d = FindGame(fixedDrives(), 3)
		if d != "" {
			say(cGreen, "    Found: "+d)
		}
	}
	if d == "" {
		say(cWhite, "    Pick the game folder (the one with "+TitleExe+").")
		d = pickFolder("Pick the game folder (the one with " + TitleExe + ")")
		if d == "" {
			d = strings.Trim(ask("Or type it here:"), `"`)
		}
	}
	if !IsGameDir(d) {
		return "", fmt.Errorf("no %s in %q", TitleExe, d)
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	_ = os.WriteFile(p.gameFile, []byte(d+"\r\n"), 0o644)
	return d, nil
}

// ------------------------------------------------------------------ screens

var heapCache = struct {
	once sync.Once
	mib  int
}{}

// heapMiB reads the NVIDIA shader heap once (larp.exe nv-profile, no admin). 0 = not NVIDIA / unknown.
func (p paths) heapMiB() int {
	heapCache.once.Do(func() {
		out, _ := command(p.exe, "nv-profile").CombinedOutput()
		heapCache.mib = HeapMiB(string(out))
	})
	return heapCache.mib
}

func showHardware(h Hardware, pr Profile, heap int) {
	section("SYSTEM")
	vram := "?"
	if h.VramMB > 0 {
		vram = fmt.Sprintf("%d GB", h.VramGB())
	}
	field("Graphics", fmt.Sprintf("%s  ·  %s", h.GPU, vram), cWhite)
	if h.Driver != "" {
		field("Driver", h.Driver, cWhite)
	}
	field("Processor", fmt.Sprintf("%s  ·  %d threads", strings.TrimSpace(h.CPU), h.Threads), cWhite)
	field("Memory", fmt.Sprintf("%d GB", h.RAMGB), cWhite)
	c := map[string]rgb{"HIGH": pGreen, "MEDIUM": pAmber, "LOW": pRed}[pr.Tier]
	fmt.Println(col(cGray, "    "+pad("Tier", 15)) + pill(pr.Tier, c) + "  " + col(cGray, pr.Why))
	if heap > 0 {
		if heap >= 1024 {
			field("Shader heap", fmt.Sprintf("%d MiB (raised)", heap), cGreen)
		} else {
			field("Shader heap", fmt.Sprintf("%d MiB (default) - raising needs admin (menu 6); VRAM guarded instead", heap), cYellow)
		}
	}
}

func consoleName(c string) string {
	if c == "series-x" {
		return "Xbox Series X"
	}
	return "Xbox Series S"
}

// ------------------------------------------------------------------ play

func (p paths) play(console string, intro bool) (int, error) {
	l, err := p.planLaunch(console, intro, true)
	if err != nil {
		return 1, err
	}
	banner()
	showHardware(l.hw, l.pr, l.HeapMiB)
	section("LAUNCH")
	field("Game", l.Title, cWhite)
	if l.HeapToS {
		field("Console", consoleName(l.Console)+"  (auto: for shader-heap stability)", cCyan)
	} else {
		field("Console", consoleName(l.Console), cCyan)
	}
	field("Frame cap", l.FPS+" fps", cCyan)
	if l.Budget == "default" {
		field("Stream budget", "the game's own", cCyan)
	} else {
		field("Stream budget", l.Budget+" MB", cCyan)
	}
	if l.Evict != "" {
		field("Evict", "past "+l.Evict+" pipelines in the GPU, the unused longest are given back", cGreen)
	}
	if l.GameSettings != "" {
		how := "set for this PC"
		if l.GameSettingsNew {
			how = "set for this PC now"
		}
		field("Game settings", l.GameSettings+"  ·  "+how, cGreen)
	}
	if l.Foresight != "" {
		field("Foresight", "shaders about to be drawn are made ahead, side by side", cGreen)
	}
	if l.HotStart != "" {
		field("Hot Start", "the "+l.HotStart+" shaders you use most are made ready at the menu", cGreen)
	}
	if l.KeepDrawn == "0" {
		field("Resident", "earlier runs' pipelines: "+l.KeepWhy, cYellow)
		say(cGray, "    The start is quicker and the heap fills far slower. A place seen in an earlier run")
		say(cGray, "    is made again from its file on disk the first time this session: a short hitch.")
	} else {
		field("Resident", "earlier runs' pipelines: "+l.KeepWhy, cCyan)
	}
	if l.HeapGuard {
		say(cYellow, fmt.Sprintf("    Shader heap is the default 512 MiB. Stream budget held at %d MB so VRAM has room", HeapGuardCeilingMB))
		say(cYellow, "    for it (guards against Device Lost). In game, F10 -> Texture Detail -1 helps too.")
	}
	if l.HeapMiB > 0 && l.HeapMiB < 1024 && l.HeapLostMin > 0 {
		say(cYellow, fmt.Sprintf("    Heap tip: last Device Lost was after %d min. Save and restart the game around %d min",
			l.HeapLostMin, SafeRestartMin(l.HeapLostMin)))
		say(cYellow, "    to clear the shader heap and keep playing without a crash.")
	}
	if l.Theme != "" {
		field("Panels", l.Theme, cCyan)
	}
	field("Shader cache", fmt.Sprintf("%d files, %d MB", l.Before.Files, l.Before.MB), cCyan)
	if l.DriverNote {
		say(cYellow, fmt.Sprintf("    New graphics driver (%s -> %s): this start builds the pipelines again.", l.OldDriver, l.NewDriver))
	}
	if l.Before.Files == 0 {
		say(cYellow, "    First start: no stored pipelines yet. They are built as you play and stored;")
		say(cYellow, "    from the next start they are all built before the game begins.")
	} else {
		say(cGray, "    \"Loading cached pipelines\" at the start builds every stored one: let it finish.")
	}
	if l.NvHint {
		say(cGray, "    Tip: menu [6] sets the NVIDIA shader heap the game layer advises (once, admin).")
	}
	field("Log", l.Log, cGray)
	fmt.Println()

	done := make(chan struct{})
	res, err := p.runLaunch(l, os.Stdin, func(t0 time.Time) {
		go liveStatus(done, t0, l.Log, p.cache, l.Before.Files, l.Before.Files > 0)
	})
	close(done)
	time.Sleep(150 * time.Millisecond)
	fmt.Println()
	if err != nil {
		return 1, err
	}
	section("SESSION")
	field("Played", fmt.Sprintf("%d min", res.Minutes), cWhite)
	field("Exit code", res.CodeText, cWhite)
	field("Shader cache", fmt.Sprintf("+%d new  ·  %d files  ·  %d MB", res.Added, res.Files, res.MB), cCyan)
	if res.DeviceLost {
		field("Health", fmt.Sprintf("GPU lost  ·  next start uses a %d%% smaller stream budget", res.Cut), cYellow)
		if l.HeapMiB > 0 && l.HeapMiB < 1024 && res.HeapLost > 0 {
			say(cYellow, fmt.Sprintf("    The 512 MiB shader heap filled after about %d min. Next time, save and restart", res.Minutes))
			say(cYellow, fmt.Sprintf("    the game around %d min to clear it. Menu [6] on an admin session is the full fix.", SafeRestartMin(res.HeapLost)))
		}
	} else {
		field("Health", "clean run, no GPU crash", cGreen)
	}
	if res.Preloaded {
		field("Note", "the game layer ended after building the cached pipelines (LARP_PRELOAD)", cYellow)
	}
	if res.Foresight > 0 {
		field("Foresight", fmt.Sprintf("%d shaders were ready before the game drew them", res.Foresight), cGreen)
	}
	if res.Waits > 0 {
		field("New pipelines", fmt.Sprintf("%d waits  ·  stored now, loaded at the next start", res.Waits), cGray)
	}
	return res.Code, nil
}

// liveStatus keeps one line up to date while the game runs: the phase (preloading or playing),
// the time and the shader cache. The phase comes from larp's own log lines.
func liveStatus(done chan struct{}, t0 time.Time, log, cache string, baseFiles int, preloading bool) {
	frames := []string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█", "▇", "▆", "▅", "▄", "▃", "▂"}
	if !colorOK {
		frames = []string{"|", "/", "-", "\\"}
	}
	var off int64
	files, tick := baseFiles, 0
	for {
		select {
		case <-done:
			return
		case <-time.After(250 * time.Millisecond):
		}
		tick++
		if tick%8 == 0 { // every 2 s: new log lines
			if f, err := os.Open(log); err == nil {
				if st, e := f.Stat(); e == nil && st.Size() > off {
					buf := make([]byte, st.Size()-off)
					n, _ := f.ReadAt(buf, off)
					off += int64(n)
					text := string(buf[:n])
					if strings.Contains(text, "the title gets its input") || strings.Contains(text, "host pipelines: all made") {
						preloading = false
					}
				}
				f.Close()
			}
		}
		if tick%20 == 1 { // every 5 s: the cache
			files = GetCacheStats(cache).Files
		}
		el := time.Since(t0)
		phase, c := "In game", pGreen
		if preloading {
			phase, c = "Loading cached pipelines", pAmber
		}
		status("    " + col(fg(c), frames[tick%len(frames)]+" "+pad(phase, 19)) +
			col(cGray, fmt.Sprintf("%02d:%02d:%02d", int(el.Hours()), int(el.Minutes())%60, int(el.Seconds())%60)) +
			col(cGray, "  ·  cache ") + col(cCyan, fmt.Sprintf("%d", files)) +
			col(cGray, fmt.Sprintf(" (+%d)", max(0, files-baseFiles))))
	}
}

// ------------------------------------------------------------------ tools

func (p paths) nvidiaFix() {
	say(cWhite, "    NVIDIA keeps 512 MB for shaders by default; the game layer advises 2048 MB against")
	say(cWhite, "    \"Device Lost\" (0x887A0005) crashes. Windows asks for administrator rights.")
	p.nvStatus()
	if !strings.HasPrefix(strings.ToLower(ask("Set it to 2048 MB now? (y/n)")), "y") {
		return
	}
	_ = os.MkdirAll(p.logs, 0o755)
	logPath := filepath.Join(p.logs, "nv-profile.log")
	_ = os.Remove(logPath)
	self, _ := os.Executable()
	// This program, as administrator, runs larp.exe nv-profile and keeps what it says in a file:
	// an administrator window of larp.exe itself closes before it can be read.
	code, err := runElevated(self, `--elevated-nv-profile "`+logPath+`"`, p.root)
	fmt.Println()
	if b, e := os.ReadFile(logPath); e == nil {
		for _, l := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"), "\n") {
			say(cGray, "      "+l)
		}
	}
	switch {
	case err != nil:
		say(cYellow, "    Not started: "+err.Error())
		return
	case code == 0:
		st := LoadState(p.state)
		st.NvHeap = 2048
		_ = SaveState(p.state, st)
		say(cGreen, "    Done. It applies from the next start.")
	default:
		say(cYellow, fmt.Sprintf("    KRD.exe nv-profile ended with %d. What it said is above (and in %s).", code, logPath))
	}
	p.nvStatus()
}

// nvStatus shows what the NVIDIA driver holds for larp.exe now (larp.exe nv-profile, no change).
func (p paths) nvStatus() {
	out, err := command(p.exe, "nv-profile").CombinedOutput()
	text := strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n"))
	if text == "" && err != nil {
		text = err.Error()
	}
	if text == "" {
		return
	}
	fmt.Println()
	say(cWhite, "    The driver now:")
	for _, l := range strings.Split(text, "\n") {
		say(cGray, "      "+l)
	}
	fmt.Println()
}

// elevatedNvProfile is this program started as administrator by nvidiaFix: it runs
// larp.exe nv-profile --mb 2048 and writes everything it says to logPath.
func elevatedNvProfile(logPath string) int {
	self, _ := os.Executable()
	root, err := FindRoot(filepath.Dir(self))
	var out []byte
	code := 1
	if err == nil {
		cmd := command(filepath.Join(root, "bin", LayerExe), "nv-profile", "--mb", "2048")
		cmd.Dir = root
		out, err = cmd.CombinedOutput()
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
	}
	if err != nil && len(out) == 0 {
		out = []byte(err.Error())
	}
	_ = os.WriteFile(logPath, out, 0o644)
	return code
}

func (p paths) defender() {
	dir := filepath.Join(p.cache, "pipelines")
	if v := os.Getenv("LARP_PIPELINE_CACHE_DIR"); v != "" {
		dir = v
	}
	_ = os.MkdirAll(dir, 0o755)
	say(cWhite, "    The first start writes about 75,000 small files (2.5 GB) of compiled shaders to:")
	say(cCyan, "    "+dir)
	say(cWhite, "    Defender scans each one. Excluding only this folder (no programs in it) speeds that up.")
	item("1", "Add the exclusion", "")
	item("2", "Remove the exclusion", "")
	item("3", "Cancel", "")
	cmdlet := ""
	switch ask("Choose:") {
	case "1":
		cmdlet = "Add-MpPreference"
	case "2":
		cmdlet = "Remove-MpPreference"
	default:
		return
	}
	// Windows' own Defender command, asked for as administrator. If it cannot run on this PC,
	// Windows Security is opened at the place to add it by hand.
	params := fmt.Sprintf(`-NoProfile -NonInteractive -Command "%s -ExclusionPath '%s'"`, cmdlet, strings.ReplaceAll(dir, "'", "''"))
	code, err := runElevated("powershell.exe", params, p.root)
	if err == nil && code == 0 {
		say(cGreen, "    Done.")
		return
	}
	say(cYellow, "    Windows did not take it this way. Add it by hand:")
	say(cWhite, "    Windows Security > Virus & threat protection > Manage settings > Exclusions >")
	say(cWhite, "    Add an exclusion > Folder, and pick the folder above. Opening Windows Security...")
	openShell("windowsdefender://threatsettings")
}

func (p paths) shaderScan() error {
	game, err := p.gameDir(false)
	if err != nil {
		return err
	}
	say(cGray, "    Looking for shaders.rpf in "+game+"...")
	files := FindShaderArchives(game)
	if len(files) == 0 {
		return fmt.Errorf("no shaders.rpf in %s", game)
	}
	_ = os.MkdirAll(p.logs, 0o755)
	outPath := filepath.Join(p.logs, "shader-scan.log")
	out, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, f := range files {
		size := int64(0)
		if st, e := os.Stat(f); e == nil {
			size = st.Size() >> 20
		}
		say(cWhite, fmt.Sprintf("   Scanning %s (%d MB)...", f, size))
		fmt.Fprintf(out, "==== %s\r\n", f)
		cmd := command(p.exe, "shader-info", "--verbose", f)
		cmd.Dir = p.root
		var buf strings.Builder
		cmd.Stdout, cmd.Stderr = &buf, &buf
		runErr := cmd.Run()
		out.WriteString(buf.String())
		lines := strings.Split(strings.TrimRight(strings.ReplaceAll(buf.String(), "\r\n", "\n"), "\n"), "\n")
		if len(lines) > 8 {
			lines = lines[len(lines)-8:]
		}
		for _, l := range lines {
			say(cGray, "      "+l)
		}
		if runErr != nil && buf.Len() == 0 {
			say(cYellow, "      KRD.exe shader-info: "+runErr.Error())
		}
	}
	say(cGray, "    Full list: "+outPath)
	fmt.Println()
	say(cGray, "    The game layer reads shaders.rpf only where it is not compressed. It builds pipelines as the")
	say(cGray, "    game hands shaders over; the layer loads every stored one at each start.")
	return nil
}

// prebuild has larp.exe translate every shader in shaders.rpf ahead of time and make its D3D12
// pipeline on this card (translate --pipelines), with the game's cache folders set, so what larp
// keeps lands where the game reads it. It shows the progress live and, at the end, whether the
// shader cache grew: that tells whether the game will use the work.
func (p paths) prebuild() error {
	game, err := p.gameDir(false)
	if err != nil {
		return err
	}
	files := FindShaderArchives(game)
	if len(files) == 0 {
		return fmt.Errorf("no shaders.rpf in %s", game)
	}
	hw := detectHardware()
	opt, err := p.options()
	if err != nil {
		return err
	}
	jobs := PreloadThreads(opt.PreloadThreads, hw.Threads)
	for _, d := range []string{p.cache, p.data, p.logs} {
		_ = os.MkdirAll(d, 0o755)
	}

	banner()
	section("PRE-BUILD SHADERS")
	say(cWhite, "    Translates every shader in shaders.rpf for this PC and builds its pipeline on")
	say(cWhite, "    "+hw.GPU+", before you play. It runs once; it can take a long time.")
	say(cGray, "    Experimental: at the end it checks whether the game's cache took the work.")
	fmt.Println()

	// How many programs: from the last scan, else a scan now.
	total := 0
	if b, e := os.ReadFile(filepath.Join(p.logs, "shader-scan.log")); e == nil {
		total = DecodedPrograms(string(b))
	}
	if total == 0 {
		say(cGray, "    Counting the shaders...")
		for _, f := range files {
			out, _ := command(p.exe, "shader-info", f).CombinedOutput()
			total += DecodedPrograms(string(out))
		}
	}
	field("Archives", fmt.Sprint(len(files)), cWhite)
	field("Programs", fmt.Sprintf("%d", total), cWhite)
	field("Workers", jobs+" threads", cWhite)
	before := GetCacheStats(p.cache)
	field("Cache before", fmt.Sprintf("%d files  ·  %d MB", before.Files, before.MB), cWhite)
	if !strings.HasPrefix(strings.ToLower(ask("Start? (y/n)")), "y") {
		return nil
	}
	fmt.Println()

	logPath := filepath.Join(p.logs, "prebuild.log")
	logf, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer logf.Close()
	env := LarpEnv(os.Environ(), p.root, "60", false)
	env = append(env, "LARP_GAME_DIR="+game)

	t0 := time.Now()
	var seen, ok, failed int
	var lastTail []string
	ranOK, usedArgs := false, ""
	for _, f := range files {
		fmt.Fprintf(logf, "==== %s\r\n", f)
		attempts := [][]string{
			{"translate", "--pipelines", "--verbose", "--jobs", jobs, f},
			{"translate", f, "--pipelines", "--verbose", "--jobs", jobs},
			{"translate", "--pipelines", "--verbose", f},
			{"translate", "--pipelines", filepath.Dir(f)},
			{"translate", "--verbose", f},
			{"translate", f},
		}
		for i, args := range attempts {
			fmt.Fprintf(logf, "> KRD.exe %s\r\n", strings.Join(args, " "))
			startSeen, startOK, startFailed := seen, ok, failed
			var tail []string
			code, usage := p.runTranslate(args, env, logf, func(line string) {
				seen++
				if len(tail) < 40 {
					tail = append(tail, line)
				}
				switch LineOutcome(line) {
				case 1:
					ok++
				case -1:
					failed++
				}
			}, func() {
				frac := 0.0
				if total > 0 {
					frac = float64(seen) / float64(total)
				}
				el := time.Since(t0)
				eta := ""
				if frac > 0.01 && frac < 1 {
					left := time.Duration(float64(el) * (1 - frac) / frac)
					eta = fmt.Sprintf("  ·  ~%d min left", int(left.Minutes())+1)
				}
				status("    " + bar(frac, 28) + col(cWhite, fmt.Sprintf(" %3d%%", int(frac*100))) +
					col(cGray, fmt.Sprintf("  %d/%d  ·  ", seen, total)) + col(cGreen, fmt.Sprintf("%d ok", ok)) +
					col(cGray, "  ·  ") + col(cRed, fmt.Sprintf("%d failed", failed)) +
					col(cGray, fmt.Sprintf("  ·  %02d:%02d%s", int(el.Minutes()), int(el.Seconds())%60, eta)))
			})
			fmt.Fprintf(logf, "exit %d\r\n", code)
			quickFail := code != 0 && seen-startSeen <= 12
			if (usage || quickFail) && i < len(attempts)-1 {
				// This form was not taken: undo its counts and try the next one.
				seen, ok, failed = startSeen, startOK, startFailed
				lastTail = tail
				continue
			}
			if quickFail {
				lastTail = tail
				ranOK = false
			} else {
				ranOK = true
				usedArgs = strings.Join(args, " ")
			}
			break
		}
	}
	fmt.Println()

	after := GetCacheStats(p.cache)
	added := after.Files - before.Files
	section("RESULT")
	field("Time", time.Since(t0).Round(time.Second).String(), cWhite)
	field("Programs", fmt.Sprintf("%d lines  ·  %d ok  ·  %d failed", seen, ok, failed), cWhite)
	field("Cache after", fmt.Sprintf("%d files  ·  %d MB  (+%d)", after.Files, after.MB, added), cCyan)
	field("Log", logPath, cGray)
	st := LoadState(p.state)
	switch {
	case !ranOK:
		say(cRed, "    KRD.exe translate did not run on shaders.rpf. What it said:")
		for _, l := range lastTail {
			say(cGray, "      "+l)
		}
		help, _ := command(p.exe, "translate", "--help").CombinedOutput()
		fmt.Fprintf(logf, "> KRD.exe translate --help\r\n%s\r\n", help)
		fmt.Println()
		say(cWhite, "    KRD.exe translate --help:")
		for _, l := range strings.Split(strings.ReplaceAll(string(help), "\r\n", "\n"), "\n") {
			if strings.TrimSpace(l) != "" {
				say(cGray, "      "+l)
			}
		}
		fmt.Println()
		say(cYellow, "    Send a picture of this screen (or logs\\prebuild.log): it shows what the command needs.")
		st.Prebuilt = time.Now().Format("2006-01-02") + " did not run"
	case added > 0:
		say(cGreen, fmt.Sprintf("    The cache took %d new files: the game finds this work ready, and the preload", added))
		say(cGreen, "    it at each start. Areas you have not visited should stutter much less.")
		say(cGray, "    Command: KRD.exe "+usedArgs)
		st.Prebuilt = time.Now().Format("2006-01-02") + fmt.Sprintf(" +%d files", added)
	default:
		say(cYellow, "    The command ran over the shaders, but the cache did not grow: KRD.exe translate")
		say(cYellow, "    checks and builds, but keeps nothing for the game. Loading the cache at each start stays")
		say(cYellow, "    the way: play with [1].")
		say(cGray, "    Command: KRD.exe "+usedArgs)
		st.Prebuilt = time.Now().Format("2006-01-02") + " ran, no cache gain"
	}
	_ = SaveState(p.state, st)
	return nil
}

var reUsage = regexp.MustCompile(`(?i)unexpected argument|unrecognized subcommand|Usage:`)

// runTranslate runs larp.exe with args, sends each output line to the log and to onLine, and
// calls onTick a few times a second. usage reports a command line larp.exe did not take.
func (p paths) runTranslate(args, env []string, logf io.Writer, onLine func(string), onTick func()) (code int, usage bool) {
	cmd := command(p.exe, args...)
	cmd.Dir = p.root
	cmd.Env = env
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(logf, "not started: %v\r\n", err)
		return -1, false
	}
	lines := make(chan string, 1024)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait(); pw.Close() }()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	n := 0
	for {
		select {
		case l, more := <-lines:
			if !more {
				<-waitErr
				onTick()
				if cmd.ProcessState != nil {
					code = cmd.ProcessState.ExitCode()
				}
				return code, code != 0 && n < 5 && usage
			}
			n++
			fmt.Fprintln(logf, l)
			if reUsage.MatchString(l) {
				usage = true
			}
			onLine(l)
		case <-tick.C:
			onTick()
		}
	}
}

// look lets the player pick the theme of larp's panels in the game and the F9 panel at the start.
func (p paths) look() error {
	opt, err := p.options()
	if err != nil {
		return err
	}
	banner()
	section("IN-GAME PANELS")
	say(cWhite, "    The look of the panels in the game (F9 and the others). Takes effect at the next PLAY.")
	fmt.Println()
	for i, n := range ThemeNames {
		t := Themes[n]
		hint := t.About
		if n == opt.OverlayTheme {
			hint += "  (now)"
		}
		hint = pill(pad(t.Color, 8), swatch(t.Color)) + "  " + col(cGray, hint)
		if n == "itzbinar" {
			primary(fmt.Sprint(i+1), n, hint)
		} else {
			item(fmt.Sprint(i+1), n, hint)
		}
	}
	item("0", "off", "nothing set: choose everything in F10")
	fmt.Println()
	choice := ask("Theme (Enter keeps it):")
	theme := opt.OverlayTheme
	if choice == "0" {
		theme = "off"
	} else if n := strings.TrimSpace(choice); n != "" {
		var k int
		if _, e := fmt.Sscan(n, &k); e == nil && k >= 1 && k <= len(ThemeNames) {
			theme = ThemeNames[k-1]
		}
	}
	section("F9 AT THE START")
	item("1", "auto", "as the game keeps it")
	item("2", "off", "")
	item("3", "mini", "")
	item("4", "medium", "")
	perf := opt.PerfOverlay
	switch ask("F9 panel (Enter keeps it):") {
	case "1":
		perf = "auto"
	case "2":
		perf = "off"
	case "3":
		perf = "mini"
	case "4":
		perf = "medium"
	}
	b, _ := os.ReadFile(p.ini)
	text := SetOption(string(b), "overlay_theme", theme)
	text = SetOption(text, "perf_overlay", perf)
	if _, err := ParseOptions(text); err != nil {
		return err
	}
	if err := os.WriteFile(p.ini, []byte(text), 0o644); err != nil {
		return err
	}
	say(cGreen, fmt.Sprintf("    Saved: panels %s, F9 %s. Press F9 / F10 in the game to see them.", theme, perf))
	return nil
}

func (p paths) zipLogs() error {
	cmd := command(p.exe, "zip-logs")
	cmd.Dir = p.root
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	err := cmd.Run()
	openShell(p.logs)
	return err
}

func (p paths) editOptions() {
	if _, err := p.options(); err != nil {
		say(cYellow, "    "+err.Error())
	}
	cmd := command("notepad.exe", p.ini)
	if cmd.Run() != nil {
		openShell(p.ini)
	}
}

// ------------------------------------------------------------------ menu

func (p paths) menu() {
	for {
		banner()
		hw := detectHardware()
		pr := PickProfile(hw)
		showHardware(hw, pr, p.heapMiB())
		g := ReadGameDirFile(p.gameFile)
		if g == "" {
			g = "(not set: found at the first play)"
		}
		section("GAME")
		field("Folder", g, cWhite)
		c := GetCacheStats(p.cache)
		field("Shader cache", fmt.Sprintf("%d files, %d MB", c.Files, c.MB), cWhite)
		if st := MigrateState(p.state); st.Prebuilt != "" {
			field("Pre-built", st.Prebuilt, cWhite)
		}
		if st := LoadState(p.state); st.BudgetCut > 0 {
			field("Learned", fmt.Sprintf("stream budget %d%% smaller after a GPU crash", st.BudgetCut), cYellow)
		}
		section("MENU")
		primary("1", "PLAY", fmt.Sprintf("auto  ·  %s  ·  %s fps", consoleName(pr.Console), pr.FrameRate))
		item("2", "Play as Series X", "more detail, needs 12+ GB")
		item("3", "Play as Series S", "for 6-12 GB cards")
		item("4", "Change game folder", "")
		item("5", "Scan shaders.rpf", "KRD.exe shader-info")
		item("P", "Pre-build all shaders", "experimental  ·  shaders.rpf, once")
		item("6", "NVIDIA shader heap fix", "once, as administrator")
		item("7", "Defender exclusion", "faster first compile")
		item("8", "Bug report ZIP", "KRD.exe zip-logs")
		item("L", "In-game panels look", "themes for F9 and the other panels")
		item("9", "Edit options.ini", "")
		item("R", "Reset learned settings", "")
		item("O", "Open the ITZBINAR folder", "")
		item("0", "Exit", "")
		var err error
		switch strings.ToLower(ask("Choose:")) {
		case "1":
			_, err = p.play("auto", false)
			if err == nil {
				pause()
			}
		case "2":
			_, err = p.play("series-x", false)
			if err == nil {
				pause()
			}
		case "3":
			_, err = p.play("series-s", false)
			if err == nil {
				pause()
			}
		case "4":
			var d string
			if d, err = p.gameDir(true); err == nil {
				say(cGreen, "    Game folder: "+d)
				time.Sleep(2 * time.Second)
			}
		case "5":
			if err = p.shaderScan(); err == nil {
				pause()
			}
		case "p":
			if err = p.prebuild(); err == nil {
				pause()
			}
		case "6":
			p.nvidiaFix()
			pause()
		case "7":
			p.defender()
			pause()
		case "8":
			if err = p.zipLogs(); err == nil {
				pause()
			}
		case "l":
			if err = p.look(); err == nil {
				pause()
			}
		case "9":
			p.editOptions()
		case "r":
			st := LoadState(p.state)
			st.BudgetCut = 0
			st.HeapLostMin, st.HeapLostPipes = 0, 0
			st.LostPipes, st.EvictHeal, st.CleanRuns = nil, 0, 0
			_ = SaveState(p.state, st)
			say(cGreen, "    Learned settings reset.")
			time.Sleep(time.Second)
		case "o":
			openShell(p.root)
		case "0", "q", "exit":
			return
		}
		if err != nil {
			say(cRed, "    Error: "+err.Error())
			pause()
		}
	}
}

// ------------------------------------------------------------------ start

func main() {
	noteConsole()
	platformInit()
	mode, intro := "window", false
	// A copy renamed series-x.exe / series-s.exe / play-auto.exe starts that way.
	self, _ := os.Executable()
	name := strings.ToLower(filepath.Base(self))
	switch {
	case strings.Contains(name, "series-x"):
		mode = "series-x"
	case strings.Contains(name, "series-s"):
		mode = "series-s"
	case strings.Contains(name, "auto"):
		mode = "auto"
	}
	args := os.Args[1:]
	shots := ""
	if len(args) == 2 && args[0] == "--elevated-nv-profile" {
		os.Exit(elevatedNvProfile(args[1]))
	}
	for i := 0; i < len(args); i++ {
		switch strings.ToLower(strings.TrimLeft(args[i], "-/")) {
		case "auto":
			mode = "auto"
		case "series-x", "x":
			mode = "series-x"
		case "series-s", "s", "seriess":
			mode = "series-s"
		case "intro":
			intro = true
		case "console", "menu":
			mode = "menu"
		case "game-dir", "gamedir":
			if i+1 < len(args) {
				i++
				gameDirArg = strings.Trim(args[i], `"`)
			}
		case "screenshots":
			if i+1 < len(args) {
				i++
				shots = args[i]
			}
		case "help", "h", "?":
			ensureConsole()
			fmt.Println("ITZBINAR.exe [--console | --auto | --series-x | --series-s] [--intro] [--game-dir <folder>]")
			return
		}
	}

	if mode != "window" {
		ensureConsole()
	}
	root, err := FindRoot(filepath.Dir(self))
	if err != nil {
		if mode == "window" && guiOnly {
			showError(err.Error())
			os.Exit(1)
		}
		banner()
		say(cRed, "    "+err.Error())
		pause()
		os.Exit(1)
	}
	p := newPaths(root)
	if err := os.Chdir(root); err != nil {
		say(cRed, "    "+err.Error())
	}
	if shots != "" {
		if err := p.screenshots(shots); err != nil {
			showError(err.Error())
			os.Exit(1)
		}
		return
	}
	if mode == "window" {
		if p.otherWindow() {
			return
		}
		err := p.startGUI()
		if err == nil {
			return
		}
		// No window could open: the console menu does everything too.
		ensureConsole()
		banner()
		say(cYellow, "    The ITZBINAR window did not open ("+err.Error()+"); the console menu follows.")
		time.Sleep(2 * time.Second)
		mode = "menu"
	}
	if mode == "menu" {
		p.menu()
		return
	}
	code, err := p.play(mode, intro)
	if err != nil {
		say(cRed, "    Error: "+err.Error())
		code = 1
	}
	pause()
	os.Exit(code)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
