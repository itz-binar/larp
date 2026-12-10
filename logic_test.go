package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseOptionsDefaultsAndOld(t *testing.T) {
	o, err := ParseOptions(DefaultOptionsIni)
	if err != nil || o != DefaultOptions() || o.Preload != "off" {
		t.Fatalf("default ini: %v %+v", err, o)
	}
	// The original package's options.ini must still be read.
	old := "\ufeff; comment\r\nframe_rate = 60\r\nstream_budget = default ; note\r\n"
	o, err = ParseOptions(old)
	if err != nil || o.FrameRate != "60" || o.StreamBudget != "default" || o.Console != "auto" {
		t.Fatalf("old ini: %v %+v", err, o)
	}
	for _, bad := range []string{"frame_rate = 50", "stream_budget = 0", "console = ps5", "nope = 1", "garbage", "preload = maybe", "preload_threads = 0"} {
		if _, err := ParseOptions(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	o, _ = ParseOptions("CONSOLE = Series-X\nstream_budget=2000\npreload_threads=6\nintro=on")
	if o.Console != "series-x" || o.StreamBudget != "2000" || o.PreloadThreads != "6" || o.Intro != "on" {
		t.Fatalf("%+v", o)
	}
}

func hw(vramGB, threads, ram int) Hardware {
	return Hardware{VramMB: uint64(vramGB*1024 - 20), Threads: threads, RAMGB: ram}
}

func TestProfile(t *testing.T) {
	cases := []struct {
		h          Hardware
		tier, cons string
		fps        string
	}{
		{hw(16, 16, 32), "HIGH", "series-x", "60"},
		{hw(12, 12, 32), "HIGH", "series-x", "60"},
		{hw(12, 8, 16), "MEDIUM", "series-s", "60"},
		{hw(8, 8, 16), "MEDIUM", "series-s", "60"},
		{hw(6, 12, 16), "LOW", "series-s", "30"},
		{hw(8, 4, 16), "LOW", "series-s", "30"},
		{Hardware{}, "LOW", "series-s", "30"},
	}
	for _, c := range cases {
		p := PickProfile(c.h)
		if p.Tier != c.tier || p.Console != c.cons || p.FrameRate != c.fps {
			t.Errorf("%+v -> %+v", c.h, p)
		}
	}
}

func TestStreamBudget(t *testing.T) {
	cases := []struct {
		h       Hardware
		console string
		opt     string
		cut     int
		want    string
	}{
		{hw(8, 8, 16), "series-s", "auto", 0, "default"}, // 5079 >= 3977
		{hw(8, 8, 16), "series-x", "auto", 0, "5079"},    // < 6236
		{hw(6, 8, 16), "series-s", "auto", 0, "3809"},
		{hw(4, 8, 16), "series-s", "auto", 0, "2539"},
		{hw(2, 8, 16), "series-s", "auto", 0, "1500"},
		{hw(12, 12, 32), "series-x", "auto", 0, "default"},
		{hw(12, 12, 32), "series-x", "auto", 15, "5300"}, // 6236*0.85
		{hw(6, 8, 16), "series-s", "auto", 40, "2285"},
		{hw(2, 8, 16), "series-s", "auto", 40, "1500"},
		{Hardware{}, "series-s", "auto", 0, "default"},
		{hw(4, 8, 16), "series-s", "default", 30, "default"},
		{hw(4, 8, 16), "series-s", "2000", 30, "2000"},
	}
	for _, c := range cases {
		if got := StreamBudget(c.h, c.console, c.opt, c.cut); got != c.want {
			t.Errorf("%dGB %s %s cut %d: %s, want %s", c.h.VramGB(), c.console, c.opt, c.cut, got, c.want)
		}
	}
}

func TestArgsAndEnv(t *testing.T) {
	got := LarpArgs(`D:\G\game_scarlett_master.exe`, "series-s", "2000", false)
	want := []string{"run", `D:\G\game_scarlett_master.exe`, "--execute", "--console", "series-s", "--stream-budget", "2000", "--", "-skipToIIS"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	got = LarpArgs("g", "series-x", "default", true)
	if !reflect.DeepEqual(got, []string{"run", "g", "--execute", "--"}) {
		t.Fatalf("%v", got)
	}
	env := LarpEnv([]string{"PATH=x", "LARP_HDR=1", "larp_old=2", "LARP_PRELOAD=1"}, "R", "60", false)
	j := strings.Join(env, "|")
	if strings.Contains(j, "HDR") || strings.Contains(j, "larp_old") || !strings.Contains(j, "PATH=x") ||
		strings.Contains(j, "LARP_PRELOAD") ||
		!strings.Contains(j, "LARP_FRAME_RATE=60") || !strings.Contains(j, "LARP_TRAINER=1") ||
		strings.Contains(j, "KEEP_GRAPHICS") {
		t.Fatalf("%v", env)
	}
	if PreloadThreads("auto", 16) != "14" || PreloadThreads("auto", 2) != "2" || PreloadThreads("5", 16) != "5" {
		t.Fatal("threads")
	}
}

func TestRunLog(t *testing.T) {
	r := ReadRunLog("x\nd3d12: the device was removed (0x887A0005)\npipelines: title threads waited for pipelines being made\n")
	if !r.DeviceLost || r.Waits != 1 {
		t.Fatalf("%+v", r)
	}
	if ReadRunLog("host pipelines: all made").DeviceLost {
		t.Fatal("clean log read as lost")
	}
	if NextCut(0, r) != 15 || NextCut(30, r) != 40 || NextCut(40, r) != 40 || NextCut(15, RunReport{}) != 15 {
		t.Fatal("cut")
	}
}

func TestFilesAndState(t *testing.T) {
	dir := t.TempDir()
	game := filepath.Join(dir, "Games", "XboxGames", "GTA")
	os.MkdirAll(game, 0o755)
	os.WriteFile(filepath.Join(game, TitleExe), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(dir, "Windows", "deep"), 0o755)
	if got := FindGame([]string{dir}, 3); got != game {
		t.Fatalf("FindGame %q", got)
	}
	if FindGame([]string{dir}, 2) != "" {
		t.Fatal("found past max depth")
	}
	os.MkdirAll(filepath.Join(game, "update", "x64"), 0o755)
	os.WriteFile(filepath.Join(game, "common.rpf"), nil, 0o644)
	os.WriteFile(filepath.Join(game, "Shaders.RPF"), nil, 0o644)
	os.WriteFile(filepath.Join(game, "update", "x64", "shaders.rpf"), nil, 0o644)
	if got := FindShaderArchives(game); len(got) != 2 {
		t.Fatalf("FindShaderArchives %v", got)
	}
	gf := filepath.Join(dir, "game-dir.txt")
	os.WriteFile(gf, []byte("\ufeff\""+game+"\"\r\n"), 0o644)
	if ReadGameDirFile(gf) != game {
		t.Fatalf("game-dir.txt %q", ReadGameDirFile(gf))
	}
	c := filepath.Join(dir, "cache", "pipelines", "a")
	os.MkdirAll(c, 0o755)
	os.WriteFile(filepath.Join(c, "1"), make([]byte, 3<<20), 0o644)
	os.WriteFile(filepath.Join(c, "2"), nil, 0o644)
	if s := GetCacheStats(filepath.Join(dir, "cache")); s.Files != 2 || s.MB != 3 {
		t.Fatalf("%+v", s)
	}
	if s := GetCacheStats(filepath.Join(dir, "none")); s.Files != 0 {
		t.Fatal("missing cache")
	}
	sp := filepath.Join(dir, "data", "larp-plus.json")
	SaveState(sp, State{Driver: "32.0", BudgetCut: 15})
	if s := LoadState(sp); s.Driver != "32.0" || s.BudgetCut != 15 {
		t.Fatalf("%+v", s)
	}
	os.MkdirAll(filepath.Join(dir, "Larp", "bin"), 0o755)
	os.WriteFile(filepath.Join(dir, "Larp", "bin", "larp.exe"), nil, 0o644)
	for _, from := range []string{filepath.Join(dir, "Larp"), filepath.Join(dir, "Larp", "bin")} {
		if r, err := FindRoot(from); err != nil || r != filepath.Join(dir, "Larp") {
			t.Fatalf("FindRoot(%s) = %s %v", from, r, err)
		}
	}
	if _, err := FindRoot(dir); err == nil {
		t.Fatal("FindRoot without larp.exe")
	}
}

func TestPrebuildParsing(t *testing.T) {
	out := "with native code   26503\n  Vs  2236\ndecoded programs   26698 (44386798 instructions)\n"
	if DecodedPrograms(out) != 26698 || DecodedPrograms("nothing") != 0 {
		t.Fatal("decoded")
	}
	cases := map[string]int{
		"0x1234 ps: translated":                 1,
		"shader: translated and cached":         1,
		"0x99 cs: does not translate (spilled)": -1,
		"host pipeline: refused":                -1,
		"host mesh pipeline: made":              1,
		"scanning shaders.rpf":                  0,
	}
	for l, want := range cases {
		if got := LineOutcome(l); got != want {
			t.Errorf("%q: %d, want %d", l, got, want)
		}
	}
}

func TestAdvisorIsNotALoss(t *testing.T) {
	log := "[advisor] NVIDIA shader heap is at default 512 MiB (can cause 0x887A0005 Device Lost crashes).\n" +
		"[advisor] Fix once from an Administrator PowerShell: larp.exe nv-profile --mb 2048\n" +
		"pipelines: preload done, leaving\n"
	if ReadRunLog(log).DeviceLost {
		t.Fatal("advisor line read as a GPU loss")
	}
	if !QuitAfterPreload(log) || QuitAfterPreload("x") {
		t.Fatal("quit after preload")
	}
	if !ReadRunLog(log + "d3d12: DXGI_ERROR_DEVICE_REMOVED 0x887A0005\n").DeviceLost {
		t.Fatal("real loss missed")
	}
	if SaneVramMB(49152, 16303) != 16303 || SaneVramMB(16376, 16303) != 16376 || SaneVramMB(16376, 0) != 16376 || SaneVramMB(0, 8192) != 8192 {
		t.Fatal("vram")
	}
}

func TestMigrateDropsOldCut(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.json")
	SaveState(p, State{BudgetCut: 40, Driver: "d"})
	if s := MigrateState(p); s.BudgetCut != 0 || s.Driver != "d" || s.Schema != stateSchema {
		t.Fatalf("%+v", s)
	}
	SaveState(p, State{BudgetCut: 15, Schema: stateSchema})
	if MigrateState(p).BudgetCut != 15 {
		t.Fatal("new cut dropped")
	}
}

func TestThemesAndSetOption(t *testing.T) {
	o, err := ParseOptions("overlay_theme = Stealth\nperf_overlay = mini")
	if err != nil || o.OverlayTheme != "stealth" || o.PerfOverlay != "mini" {
		t.Fatalf("%v %+v", err, o)
	}
	if _, err := ParseOptions("overlay_theme = pink"); err == nil {
		t.Fatal("pink taken")
	}
	env := strings.Join(OverlayEnv(o, false), "|")
	if !strings.Contains(env, "LARP_PANEL_COLOR=black") || !strings.Contains(env, "LARP_PANEL_OPACITY=25") || !strings.Contains(env, "LARP_PERF_OVERLAY=mini") {
		t.Fatal(env)
	}
	if len(OverlayEnv(Options{OverlayTheme: "off", PerfOverlay: "auto"}, true)) != 0 {
		t.Fatal("off sets something")
	}
	// Every theme uses values larp's F10 menu offers.
	colors := "black plum graphite navy petrol forest wine violet brown midnight"
	for _, n := range ThemeNames {
		th := Themes[n]
		if !strings.Contains(colors, th.Color) || !oneOf(th.Corner, "top-left", "top-right", "bottom-left", "bottom-right") ||
			!oneOf(th.Opacity, "0", "25", "50", "75", "100") || !oneOf(th.Scale, "50", "60", "70", "80", "90", "100", "110", "120", "130", "140", "150") {
			t.Errorf("theme %s: %+v", n, th)
		}
	}
	ini := "; c\r\nconsole = auto ; keep\r\nintro = off\r\n"
	got := SetOption(SetOption(ini, "intro", "on"), "overlay_theme", "wine")
	o, err = ParseOptions(got)
	if err != nil || o.Intro != "on" || o.OverlayTheme != "wine" || !strings.Contains(got, "; c") {
		t.Fatalf("%q %v", got, err)
	}
	if o, _ := ParseOptions(DefaultOptionsIni); o.OverlayTheme != "itzbinar" || o.PerfOverlay != "auto" {
		t.Fatal("defaults")
	}
}

func TestExitText(t *testing.T) {
	if !strings.Contains(ExitText(2289696773), "0x887A0005") || !strings.Contains(ExitText(2289696773), "Device Lost") {
		t.Fatal(ExitText(2289696773))
	}
	if ExitText(0) != "0 (ended normally)" || ExitText(1) != "1" || !strings.HasPrefix(ExitText(-1073741819), "0xC0000005") {
		t.Fatal(ExitText(-1073741819))
	}
}

func TestHeapParsingAndGuard(t *testing.T) {
	raised := `larp.exe: profile "Larp (shader heap)", shader heap 2048 MiB (0x80000000)`
	def := "larp.exe: in no profile, shader heap not set (the driver's 512 MiB)"
	if HeapMiB(raised) != 2048 || HeapMiB(def) != 512 || HeapMiB("nothing about nvidia") != 0 {
		t.Fatalf("%d %d %d", HeapMiB(raised), HeapMiB(def), HeapMiB("x"))
	}
	// 4.7: the textures' budget is never held down for the shader heap.
	if b, cut := HeapSafeBudget("default", "auto", 512); b != "default" || cut {
		t.Fatalf("default: %s %v", b, cut)
	}
	if b, _ := HeapSafeBudget("5079", "auto", 512); b != "5079" {
		t.Fatalf("5079: %s", b)
	}
	// Already low enough, or heap raised, or user-set, or non-NVIDIA: unchanged.
	if b, cut := HeapSafeBudget("2500", "auto", 512); b != "2500" || cut {
		t.Fatal("2500 changed")
	}
	if b, _ := HeapSafeBudget("default", "auto", 2048); b != "default" {
		t.Fatal("raised heap capped")
	}
	if b, _ := HeapSafeBudget("default", "4000", 512); b != "default" {
		t.Fatal("user budget capped")
	}
	if b, _ := HeapSafeBudget("default", "auto", 0); b != "default" {
		t.Fatal("unknown heap capped")
	}
}

func TestHeapWatchdog(t *testing.T) {
	if RecordHeapLoss(0, 36) != 36 || RecordHeapLoss(36, 50) != 36 || RecordHeapLoss(36, 20) != 20 || RecordHeapLoss(0, 0) != 1 {
		t.Fatal("record")
	}
	if SafeRestartMin(36) != 31 || SafeRestartMin(7) != 5 || SafeRestartMin(5) != 5 {
		t.Fatal("safe restart")
	}
	// 4.7: never Series S by itself (its textures are smaller).
	if c, s := StabilityConsole("series-x", true, 512, 36); c != "series-x" || s {
		t.Fatalf("auto: %s %v", c, s)
	}
	if c, s := StabilityConsole("series-x", false, 512, 36); c != "series-x" || s {
		t.Fatal("forced x downgraded")
	}
	if c, _ := StabilityConsole("series-x", true, 2048, 36); c != "series-x" {
		t.Fatal("raised heap downgraded")
	}
	if c, _ := StabilityConsole("series-x", true, 512, 0); c != "series-x" {
		t.Fatal("no loss recorded downgraded")
	}
	if c, _ := StabilityConsole("series-s", true, 512, 36); c != "series-s" {
		t.Fatal("already S changed")
	}
}

func TestKeepDrawn(t *testing.T) {
	cases := []struct {
		opt  string
		heap int
		want string
	}{
		{"auto", 512, "0"}, {"auto", 2048, ""}, {"auto", 0, ""},
		{"off", 2048, "0"}, {"on", 512, ""},
	}
	for _, c := range cases {
		if v, _ := KeepDrawnEnv(c.opt, c.heap); v != c.want {
			t.Errorf("%s %d: %q", c.opt, c.heap, v)
		}
	}
	o, err := ParseOptions(DefaultOptionsIni)
	if err != nil || o.KeepDrawn != "auto" {
		t.Fatal(err, o.KeepDrawn)
	}
	if _, err := ParseOptions("keep_drawn = maybe"); err == nil {
		t.Fatal("maybe taken")
	}
}

func TestEvictEnv(t *testing.T) {
	if EvictEnv("auto", 512, true, false, 12000) != "12000" || EvictEnv("auto", 2048, true, false, 12000) != "" || EvictEnv("auto", 512, false, false, 12000) != "" ||
		EvictEnv("off", 512, true, true, 12000) != "" || EvictEnv("30000", 2048, true, true, 12000) != "30000" ||
		EvictEnv("auto", 512, true, true, 12000) != "smart:12000" || EvictEnv("smart", 2048, true, true, 9000) != "smart:9000" ||
		EvictEnv("smart", 512, true, false, 12000) != "12000" {
		t.Fatal("evict env")
	}
	if o, err := ParseOptions("evict_pipelines = 25000"); err != nil || o.Evict != "25000" {
		t.Fatal(err)
	}
	for _, bad := range []string{"evict_pipelines = 500", "evict_pipelines = on"} {
		if _, err := ParseOptions(bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.exe"), filepath.Join(dir, "b.exe")
	os.WriteFile(a, []byte("xx LARP_EVICT_PIPELINES yy"), 0o644)
	os.WriteFile(b, []byte("nothing"), 0o644)
	if !ExeHas(a, "LARP_EVICT_PIPELINES") || ExeHas(b, "LARP_EVICT_PIPELINES") || ExeHas(filepath.Join(dir, "none"), "x") {
		t.Fatal("ExeHas")
	}
}

func TestItzbinarColour(t *testing.T) {
	o := Options{OverlayTheme: "itzbinar", PerfOverlay: "auto"}
	if !strings.Contains(strings.Join(OverlayEnv(o, true), "|"), "LARP_PANEL_COLOR=itzbinar") ||
		!strings.Contains(strings.Join(OverlayEnv(o, false), "|"), "LARP_PANEL_COLOR=violet") {
		t.Fatal("itzbinar colour")
	}
}

func TestEvictCeilingLearns(t *testing.T) {
	if EvictCeiling(0) != 12000 || EvictCeiling(10000) != 7500 || EvictCeiling(2000) != 4000 || EvictCeiling(40000) != 12000 {
		t.Fatal(EvictCeiling(0), EvictCeiling(10000), EvictCeiling(2000), EvictCeiling(40000))
	}
	if RecordHeapPipes(0, 9000) != 9000 || RecordHeapPipes(9000, 11000) != 9000 || RecordHeapPipes(9000, 0) != 9000 {
		t.Fatal("RecordHeapPipes")
	}
	log := "INFO pipelines: in card (ITZBINAR) resident=8100 limit=9600 ceiling=12000\nINFO pipelines: in card (ITZBINAR) resident=9350 limit=9600 ceiling=12000\nERROR 0x887A0005 device removed\nINFO pipelines: in card (ITZBINAR) resident=1 limit=9600"
	if r := ReadRunLog(log); !r.DeviceLost || r.Resident != 9350 {
		t.Fatal(r)
	}
}

func TestPlayThreadsAutoIsLarpsOwn(t *testing.T) {
	if PlayThreadsEnv("auto", true) != "" || PlayThreadsEnv("max", true) != "" || PlayThreadsEnv("low", true) != "low" || PlayThreadsEnv("low", false) != "" {
		t.Fatal("play threads")
	}
}

func TestReadRunLogThroughColourCodes(t *testing.T) {
	// How tracing-subscriber writes a field with colours on (the default when not told NO_COLOR).
	line := "\x1b[2m2026-12-08T18:20:01Z\x1b[0m \x1b[32m INFO\x1b[0m \x1b[2mlarp_gpu::pipeline::make\x1b[0m\x1b[2m:\x1b[0m pipelines: in card (ITZBINAR) \x1b[3mresident\x1b[0m\x1b[2m=\x1b[0m9350 \x1b[3mlimit\x1b[0m\x1b[2m=\x1b[0m9600\n"
	lost := "\x1b[31mERROR\x1b[0m host: the device was removed (0x887A0005 DXGI_ERROR_DEVICE_REMOVED)\n"
	r := ReadRunLog(line + lost)
	if !r.DeviceLost || r.Resident != 9350 {
		t.Fatal(r)
	}
	if StripANSI("a\x1b[0m\x1b[2m=\x1b[0mb") != "a=b" {
		t.Fatal("strip")
	}
}

func TestHotStartEnv(t *testing.T) {
	cases := []struct {
		opt     string
		heap    int
		capable bool
		evict   string
		ceiling int
		want    string
	}{
		{"auto", 512, true, "smart:12000", 12000, "6000"},
		{"auto", 512, true, "smart:6000", 6000, "3000"},
		{"auto", 2048, true, "smart:12000", 12000, ""},
		{"auto", 512, false, "smart:12000", 12000, ""},
		{"auto", 512, true, "", 12000, ""},
		{"off", 512, true, "smart:12000", 12000, ""},
		{"8000", 512, true, "smart:12000", 12000, "8000"},
		{"20000", 512, true, "smart:12000", 12000, "9600"},
		{"0", 512, true, "smart:12000", 12000, ""},
		// The number the options set for recycling, not the learned ceiling.
		{"auto", 512, true, "9000", 4000, "4500"},
		{"auto", 512, true, "smart:7000", 12000, "3500"},
	}
	for _, c := range cases {
		if got := HotStartEnv(c.opt, c.heap, c.capable, c.evict, c.ceiling); got != c.want {
			t.Errorf("HotStartEnv(%q,%d,%v,%q,%d) = %q, want %q", c.opt, c.heap, c.capable, c.evict, c.ceiling, got, c.want)
		}
	}
	o, err := ParseOptions(DefaultOptionsIni)
	if err != nil || o.HotStart != "auto" {
		t.Fatalf("default hot_start: %q %v", o.HotStart, err)
	}
}

func TestHeapLearningHealsAndUsesTheMedian(t *testing.T) {
	var s State
	if s.EvictCeilingNow() != EvictCeilingDefault {
		t.Fatal(s.EvictCeilingNow())
	}
	// Clean sessions with nothing learned change nothing.
	s.LearnHeap(false, 0, 60)
	if s.CleanRuns != 0 || s.EvictHeal != 0 {
		t.Fatal(s)
	}
	s.LearnHeap(true, 4200, 37) // 3150 -> the floor
	if got := s.EvictCeilingNow(); got != EvictFloor {
		t.Fatal(got)
	}
	s.LearnHeap(false, 0, 10) // too short to count
	s.LearnHeap(false, 0, 25)
	s.LearnHeap(false, 0, 40)
	if got := s.EvictCeilingNow(); got != EvictFloor+2*EvictHealStep || s.CleanRuns != 2 {
		t.Fatal(got, s.CleanRuns)
	}
	// Two more crashes: the median of 4200, 12000, 11000 is 11000 -> 8000; healing starts over.
	s.LearnHeap(true, 12000, 50)
	s.LearnHeap(true, 11000, 45)
	if got := s.EvictCeilingNow(); got != 8000 || s.EvictHeal != 0 {
		t.Fatal(got, s.EvictHeal)
	}
	// Only the last three are kept; healing stops at the default.
	s.LearnHeap(true, 16000, 60)
	if len(s.LostPipes) != LostPipesKept || s.LostPipes[0] != 12000 {
		t.Fatal(s.LostPipes)
	}
	for range 20 {
		s.LearnHeap(false, 0, 30)
	}
	if got := s.EvictCeilingNow(); got != EvictCeilingDefault {
		t.Fatal(got)
	}
	// The one count of earlier versions is the first sample.
	old := State{HeapLostPipes: 4000}
	if old.EvictCeilingNow() != EvictFloor {
		t.Fatal(old.EvictCeilingNow())
	}
}

func TestMigrationKeepsTheOldCrashCount(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	SaveState(p, State{HeapLostPipes: 4100, BudgetCut: 15, Schema: 25})
	s := MigrateState(p)
	if len(s.LostPipes) != 1 || s.LostPipes[0] != 4100 || s.BudgetCut != 15 || s.Schema != stateSchema {
		t.Fatal(s)
	}
}

func TestForesightEnvAndLog(t *testing.T) {
	cases := []struct {
		opt     string
		capable bool
		evict   string
		heap    int
		want    string
	}{
		{"auto", true, "smart:12000", 512, "1"},
		{"auto", true, "", 2048, "1"},
		{"auto", true, "", 512, ""},
		{"off", true, "smart:12000", 512, ""},
		{"auto", false, "smart:12000", 512, ""},
	}
	for _, c := range cases {
		if got := ForesightEnv(c.opt, c.capable, c.evict, c.heap); got != c.want {
			t.Errorf("ForesightEnv(%+v) = %q", c, got)
		}
	}
	if EvictNumber("smart:9000", 1) != 9000 || EvictNumber("6000", 1) != 6000 || EvictNumber("", 7) != 7 {
		t.Fatal("EvictNumber")
	}
	log := "INFO pipelines: ITZBINAR FORESIGHT: the pipelines likely to be asked for next are made ahead learned=0\n" +
		"\x1b[2m INFO\x1b[0m pipelines: ITZBINAR FORESIGHT \x1b[3mstarted\x1b[0m=40 ready_in_time=12 late=3\n" +
		"INFO pipelines: ITZBINAR FORESIGHT started=90 ready_in_time=71 late=5\n"
	if r := ReadRunLog(log); r.Foresight != 71 {
		t.Fatal(r.Foresight)
	}
	if o, _ := ParseOptions(DefaultOptionsIni); o.Foresight != "auto" {
		t.Fatal(o.Foresight)
	}
}
