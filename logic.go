// ITZBINAR - by itzbinar. Telegram: itz_binar01  TikTok: itz._.binar
// A launcher for larp (https://github.com/gamingwithhomie/larp), GPL-3.0-or-later.
// larp.exe is by gamingwithhomie and contributors; this launcher is by itzbinar.
//
// This file holds the logic that does not touch Windows, so it is tested on any system.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	Brand    = "itzbinar"
	Edition  = "ITZBINAR"
	Version  = "5.2"
	TitleExe = "game_scarlett_master.exe"

	ownBudgetX = 6236 // the game's own stream budget as a Series X, MB
	ownBudgetS = 3977 // as a Series S
)

// ------------------------------------------------------------------ options.ini

type Options struct {
	Console        string // auto, series-x, series-s
	FrameRate      string // auto, 30, 40, 60
	StreamBudget   string // auto, default, MB
	Preload        string // on, off: old key, read and left alone (see LarpEnv)
	PreloadThreads string // auto, N: threads for the shader pre-build
	Intro          string // on, off
	OverlayTheme   string // itzbinar, midnight, stealth, petrol, wine, off
	PerfOverlay    string // auto, off, mini, medium
	KeepDrawn      string // auto, on, off: larp's LARP_KEEP_DRAWN_PIPELINES
	Evict          string // auto, off, or a count: LARP_EVICT_PIPELINES (itzbinar larp.exe)
	PlayThreads    string // auto, max, low, medium, high or N: LARP_PIPELINE_PLAY_THREADS
	Analysis       string // off, on: LARP_CARD_TIMES (where the card's time goes, in the log)
	HotStart       string // auto, off, or N: LARP_HOT_PIPELINES (Hot Start)
	TextProbe      string // off, on: LARP_TEXT_PROBE (finds the game's text, for the Kurdish translation)
	Foresight      string // auto, off: LARP_FORESIGHT (makes the shaders about to be drawn ahead)
	GameSettings   string // auto, quality, fps, off: the game's picture options set for this PC
	Language       string // auto, ckb, ar, en: the window's language
	Display        string // auto, fullscreen, window: the game's window at the start (LARP_DISPLAY_MODE)
	PadKeys        string // auto, off: Q and R on the keyboard for a controller player (LARP_PAD_KEYS)
}

func DefaultOptions() Options {
	return Options{Console: "auto", FrameRate: "auto", StreamBudget: "auto", Preload: "off", PreloadThreads: "auto", Intro: "off", OverlayTheme: "itzbinar", PerfOverlay: "auto", KeepDrawn: "auto", Evict: "auto", PlayThreads: "auto", Analysis: "off", HotStart: "auto", TextProbe: "off", Foresight: "auto", GameSettings: "auto", Language: "auto", Display: "auto", PadKeys: "auto"}
}

var (
	reNumber  = regexp.MustCompile(`^[1-9][0-9]?$`)
	reEvict   = regexp.MustCompile(`^(auto|smart|off|[1-9][0-9]{3,6})$`)
	reBudget  = regexp.MustCompile(`^(auto|default|[1-9][0-9]{0,6})$`)
	reThreads = regexp.MustCompile(`^(auto|[1-9][0-9]?)$`)
)

func oneOf(v string, set ...string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// ParseOptions reads `key = value` lines; `;` or `#` starts a comment. Keys left out keep their default.
func ParseOptions(text string) (Options, error) {
	o := DefaultOptions()
	text = strings.TrimPrefix(text, "\ufeff")
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := line
		if i := strings.IndexAny(t, ";#"); i >= 0 {
			t = t[:i]
		}
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		kv := strings.SplitN(t, "=", 2)
		if len(kv) != 2 {
			return o, fmt.Errorf("options.ini line %d: not an option: %s", n+1, strings.TrimSpace(line))
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		v := strings.ToLower(strings.TrimSpace(kv[1]))
		switch k {
		case "console":
			if !oneOf(v, "auto", "series-x", "series-s") {
				return o, fmt.Errorf("options.ini: console is auto, series-x or series-s, not %q", v)
			}
			o.Console = v
		case "frame_rate":
			if !oneOf(v, "auto", "30", "40", "60") {
				return o, fmt.Errorf("options.ini: frame_rate is auto, 30, 40 or 60, not %q", v)
			}
			o.FrameRate = v
		case "stream_budget":
			if !reBudget.MatchString(v) {
				return o, fmt.Errorf("options.ini: stream_budget is auto, default or a number of MB, not %q", v)
			}
			o.StreamBudget = v
		case "preload":
			if !oneOf(v, "on", "off") {
				return o, fmt.Errorf("options.ini: preload is on or off, not %q", v)
			}
			o.Preload = v
		case "preload_threads":
			if !reThreads.MatchString(v) {
				return o, fmt.Errorf("options.ini: preload_threads is auto or a number, not %q", v)
			}
			o.PreloadThreads = v
		case "overlay_theme":
			if _, ok := Themes[v]; !ok && v != "off" {
				return o, fmt.Errorf("options.ini: overlay_theme is %s or off, not %q", strings.Join(ThemeNames, ", "), v)
			}
			o.OverlayTheme = v
		case "keep_drawn":
			if !oneOf(v, "auto", "on", "off") {
				return o, fmt.Errorf("options.ini: keep_drawn is auto, on or off, not %q", v)
			}
			o.KeepDrawn = v
		case "display":
			if !oneOf(v, "auto", "fullscreen", "window") {
				return o, fmt.Errorf("options.ini: display is auto, fullscreen or window, not %q", v)
			}
			o.Display = v
		case "pad_keys":
			if !oneOf(v, "auto", "off") {
				return o, fmt.Errorf("options.ini: pad_keys is auto or off, not %q", v)
			}
			o.PadKeys = v
		case "language":
			if !oneOf(v, "auto", "ckb", "ar", "en") {
				return o, fmt.Errorf("options.ini: language is auto, ckb, ar or en, not %q", v)
			}
			o.Language = v
		case "analysis":
			if !oneOf(v, "off", "on") {
				return o, fmt.Errorf("options.ini: analysis is off or on, not %q", v)
			}
			o.Analysis = v
		case "game_settings":
			if !oneOf(v, "auto", "quality", "fps", "off") {
				return o, fmt.Errorf("options.ini: game_settings is auto, quality, fps or off, not %q", v)
			}
			o.GameSettings = v
		case "foresight":
			if !oneOf(v, "auto", "off", "on") {
				return o, fmt.Errorf("options.ini: foresight is auto or off, not %q", v)
			}
			o.Foresight = v
		case "text_probe":
			if !oneOf(v, "off", "on") {
				return o, fmt.Errorf("options.ini: text_probe is off or on, not %q", v)
			}
			o.TextProbe = v
		case "hot_start":
			if !oneOf(v, "auto", "off") && !reNumber.MatchString(v) {
				return o, fmt.Errorf("options.ini: hot_start is auto, off or a number, not %q", v)
			}
			o.HotStart = v
		case "play_threads":
			if !oneOf(v, "auto", "max", "low", "medium", "high") && !reNumber.MatchString(v) {
				return o, fmt.Errorf("options.ini: play_threads is auto, max, low, medium, high or a number, not %q", v)
			}
			o.PlayThreads = v
		case "evict_pipelines":
			if !reEvict.MatchString(v) {
				return o, fmt.Errorf("options.ini: evict_pipelines is auto, smart, off or a number of 1000 or more, not %q", v)
			}
			o.Evict = v
		case "perf_overlay":
			if !oneOf(v, "auto", "off", "mini", "medium") {
				return o, fmt.Errorf("options.ini: perf_overlay is auto, off, mini or medium, not %q", v)
			}
			o.PerfOverlay = v
		case "intro":
			if !oneOf(v, "on", "off") {
				return o, fmt.Errorf("options.ini: intro is on or off, not %q", v)
			}
			o.Intro = v
		default:
			return o, fmt.Errorf("options.ini line %d: not an option: %s", n+1, strings.TrimSpace(line))
		}
	}
	return o, nil
}

const DefaultOptionsIni = `; ITZBINAR v4 by itzbinar. Read by ITZBINAR.exe at each start (or change it in the window: Settings).
; "auto" means: picked for this PC (GPU, video memory, RAM, CPU) at each start.

; Console the game sees: auto, series-x, series-s.
console = auto

; Frames a second the game aims for: auto, 30, 40, 60. The game's own is 30.
frame_rate = auto

; The game's budget for streamed textures and geometry in MB: auto, default (the game's own:
; 6236 as a Series X, 3977 as a Series S) or a number such as 2000. auto fits it to the card,
; and lowers it after a run that lost the GPU (menu: reset the learned settings to undo that).
stream_budget = auto

; The game layer loads every cached shader pipeline at each start ("Loading cached pipelines"),
; before the game gets input. Nothing to set for that.

; Threads for the shader pre-build of the menu (P): auto (all but two) or a number.
preload_threads = auto

; The game's intro video: on, off.
intro = off

; Look of the panels in the game (F9 performance panel and the others):
;   itzbinar  violet, top right          midnight  dark blue, top left
;   stealth   black, small, see-through  petrol    petrol, larger, top right
;   wine      wine red, bottom right     off       nothing set: choose it all in F10
; A theme fixes these settings, so F10 shows them as set from outside.
overlay_theme = itzbinar

; The F9 panel at the start: auto (as the game keeps it), off, mini, medium.
perf_overlay = auto

; At each start the game layer makes every pipeline drawn in earlier runs and keeps them all in the
; GPU ("Loading cached pipelines"). That is smooth, but it fills NVIDIA's shader heap from
; the first minute: with the default 512 MiB heap it ends in Device Lost (0x887A0005).
;   auto  off while the heap is 512 MiB (menu 6 not done), on once it is raised
;   on    keep them all (smoothest; needs the raised heap)
;   off   keep only what this session draws; a place seen in an earlier run is
;         made again from its file on disk the first time this session (a short hitch)
keep_drawn = auto

; Only with the ITZBINAR game layer (bin\KRD.exe, it is detected): past this many graphics pipelines in
; the GPU, those unused longest are given back and made again from disk when next drawn,
; so the 512 MiB shader heap never fills.
;   auto   smart while the heap is 512 MiB, off once it is raised
; smart  the limit moves by itself under 12000 (lower after a crash): up when pipelines it gave back are drawn
;          again soon (fewer hitches), down when the card's memory is full; often-drawn
;          pipelines stay longest
;   off, or a fixed number (1000 or more)
evict_pipelines = auto

; Only with the ITZBINAR game layer: how many threads keep making shaders once you are in
; the game (at the menu all of them work). Fewer leaves the processor to the game itself
; (smoother frames); more makes new places' shaders sooner. A shader the game is waiting
; for always goes first.
;   auto    as many as KRD picks (the same as max)
;   max     as many as KRD picks (three quarters)
;   low, medium, high, or a number
play_threads = auto

; Analysis: the game layer writes into the log, every few seconds, where the card's time goes
; (by what ran) beside its frame line. Costs a little; turn it on for one session, then
; Tools > Zip logs and send the zip.  off | on
analysis = off

; Hot Start (only with the ITZBINAR game layer and pipeline recycling on): the shaders you
; use most, learned from your own sessions, are made ready at the menu, so the places you
; play most have no stutter. The same shaders the game makes, nothing looks different.
; The first session learns; from the second one it works.
;   auto   half of the recycling ceiling (6000 at first), only with the 512 MiB shader heap
;   off    never;  or a number
hot_start = auto

; FORESIGHT (only with the ITZBINAR game layer): when the game asks for the first shader of a
; place, the ones that usually come with it are made at once, side by side, before the game
; draws them, instead of one after the other while the picture waits. Learned from your own
; sessions (from the first one it also uses the shaders the game created together). The same
; shaders, nothing looks different, nothing is skipped; only while the card has room.
;   auto   on (with pipeline recycling, or a raised shader heap)
;   off    never
foresight = auto

; The game's picture options (F10), set for this PC by ITZBINAR: the screen's size, DLSS (or FSR
; on AMD) with sharpening, frame generation 2x where the card has it, Reflex, full textures.
; Written once; after that F10 is yours (a change you make there stays) until this changes.
;   auto     quality
;   quality  upscaled from 2/3 of the picture, sharpening 0.3: the best look
;   fps      from 0.58 (balanced), sharpening 0.4: more frames, a little softer
;   off      ITZBINAR never touches them
game_settings = auto

; The game's window at the start: auto / fullscreen = borderless over the whole screen, window = a
; window. (Alt+Enter switches in the game.)
display = auto

; Playing with a controller: Q on the keyboard switches the game between full screen and a window,
; R ends the game. Only while the controller is what you play with; with the keyboard and mouse,
; Q and R are the game's.  auto | off
pad_keys = auto

; Kurdish translation, step 1 (only with the ITZBINAR game layer): finds where the game keeps
; its own text and saves what it finds to logs\text-probe. Read-only, changes nothing in the
; game. Turn on for one session (menus, a mission, subtitles), then zip logs\text-probe and
; send it.  off | on
text_probe = off

; The ITZBINAR window's language: auto, ckb (Kurdish Sorani), ar (Arabic), en (English).
language = auto

; The upscaler (DLSS or FSR), frame generation and Reflex are set in the game, menu F10.
`

// ------------------------------------------------------------------ in-game panels

// Theme is a look for larp's panels, in the values larp's own F10 menu offers.
type Theme struct {
	Name, Color, Corner, Opacity, Scale, Detail, About string
}

var ThemeNames = []string{"itzbinar", "midnight", "stealth", "petrol", "wine"}

var Themes = map[string]Theme{
	"itzbinar": {"itzbinar", "violet", "top-right", "75", "100", "1", "violet, top right, frame time and 1% low"},
	"midnight": {"midnight", "midnight", "top-left", "75", "100", "1", "dark blue, top left"},
	"stealth":  {"stealth", "black", "top-left", "25", "80", "0", "black, small, see-through"},
	"petrol":   {"petrol", "petrol", "top-right", "75", "120", "1", "petrol, larger, top right"},
	"wine":     {"wine", "wine", "bottom-right", "75", "100", "1", "wine red, bottom right"},
}

// OverlayEnv gives the LARP_PANEL_* and LARP_PERF_OVERLAY variables for the options.
// itzbinarExe: larp.exe is the itzbinar build, whose panels have the itzbinar colour; the
// itzbinar theme uses it there, and violet with any other larp.exe.
func OverlayEnv(o Options, itzbinarExe bool) []string {
	var env []string
	if t, ok := Themes[o.OverlayTheme]; ok {
		color := t.Color
		if o.OverlayTheme == "itzbinar" && itzbinarExe {
			color = "itzbinar"
		}
		env = append(env,
			"LARP_PANEL_COLOR="+color,
			"LARP_PANEL_CORNER="+t.Corner,
			"LARP_PANEL_OPACITY="+t.Opacity,
			"LARP_PANEL_SCALE="+t.Scale,
			"LARP_PANEL_SMALL_DETAIL="+t.Detail,
		)
	}
	if o.PerfOverlay != "auto" {
		env = append(env, "LARP_PERF_OVERLAY="+o.PerfOverlay)
	}
	return env
}

// SetOption changes key's value in options.ini text, keeping every comment; a missing key is added.
func SetOption(text, key, value string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		t := line
		if j := strings.IndexAny(t, ";#"); j >= 0 {
			t = t[:j]
		}
		kv := strings.SplitN(t, "=", 2)
		if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), key) {
			lines[i] = key + " = " + value
			return strings.Join(lines, "\r\n")
		}
	}
	out := strings.TrimRight(strings.Join(lines, "\r\n"), "\r\n")
	return out + "\r\n" + key + " = " + value + "\r\n"
}

// ------------------------------------------------------------------ hardware and profile

type Hardware struct {
	GPU      string
	VendorID uint32
	VramMB   uint64
	Driver   string
	RAMGB    int
	Threads  int
	CPU      string
}

func (h Hardware) VramGB() int { return int(math.Round(float64(h.VramMB) / 1024)) }

func (h Hardware) Vendor() string {
	switch h.VendorID {
	case 0x10DE:
		return "nvidia"
	case 0x1002, 0x1022:
		return "amd"
	case 0x8086:
		return "intel"
	}
	n := strings.ToLower(h.GPU)
	switch {
	case strings.Contains(n, "nvidia") || strings.Contains(n, "geforce") || strings.Contains(n, "rtx") || strings.Contains(n, "gtx"):
		return "nvidia"
	case strings.Contains(n, "amd") || strings.Contains(n, "radeon"):
		return "amd"
	case strings.Contains(n, "intel") || strings.Contains(n, "arc"):
		return "intel"
	}
	return "other"
}

type Profile struct {
	Tier      string
	Console   string
	FrameRate string
	Why       string
}

// PickProfile chooses the console and frame-rate cap a PC holds steadily.
func PickProfile(h Hardware) Profile {
	v, c, r := h.VramGB(), h.Threads, h.RAMGB
	switch {
	case v >= 12 && c >= 12 && r >= 32:
		return Profile{"HIGH", "series-x", "60", "12+ GB video memory, 12+ threads, 32+ GB RAM"}
	case v >= 8 && c >= 8 && r >= 16:
		return Profile{"MEDIUM", "series-s", "60", "8+ GB video memory: Series S keeps memory and frame time steady"}
	default:
		return Profile{"LOW", "series-s", "30", "under 8 GB video memory, 8 threads or 16 GB RAM: a steady 30 beats an unsteady 60"}
	}
}

func ownBudget(console string) int {
	if console == "series-x" {
		return ownBudgetX
	}
	return ownBudgetS
}

// StreamBudget returns "default" or a number of MB for --stream-budget.
// auto: the game's own when the card holds it, else 62% of video memory (at least 1500 MB);
// then smaller by cutPercent, learned from runs that lost the GPU.
func StreamBudget(h Hardware, console, opt string, cutPercent int) string {
	if opt != "auto" {
		return opt
	}
	own := ownBudget(console)
	base, budget := own, "default"
	if h.VramMB > 0 {
		fit := int(float64(h.VramGB()) * 1024 * 0.62)
		if fit < own {
			if fit < 1500 {
				fit = 1500
			}
			base, budget = fit, strconv.Itoa(fit)
		}
	}
	if cutPercent > 0 {
		b := base * (100 - cutPercent) / 100
		if b < 1500 {
			b = 1500
		}
		budget = strconv.Itoa(b)
	}
	return budget
}

func PreloadThreads(opt string, threads int) string {
	if opt != "auto" {
		return opt
	}
	t := threads - 2
	if t < 2 {
		t = 2
	}
	return strconv.Itoa(t)
}

// LarpArgs are the arguments larp.exe runs the game with (as the original launch.ps1).
func LarpArgs(title, console, budget string, intro bool) []string {
	a := []string{"run", title, "--execute"}
	if console == "series-s" {
		a = append(a, "--console", "series-s")
	}
	if budget != "default" {
		a = append(a, "--stream-budget", budget)
	}
	a = append(a, "--")
	if !intro {
		a = append(a, "-skipToIIS")
	}
	return a
}

// LarpEnv is the environment for larp.exe: the caller's, less every LARP_ variable, plus ours.
// LARP_PRELOAD is never set: in larp it builds the cached pipelines and then quits the game
// ("pipelines: preload done, leaving"). larp loads them at each start without it.
func LarpEnv(base []string, root, frameRate string, keepPipelines bool) []string {
	env := make([]string, 0, len(base)+12)
	for _, e := range base {
		if !strings.HasPrefix(strings.ToUpper(e), "LARP_") {
			env = append(env, e)
		}
	}
	bin := filepath.Join(root, "bin")
	env = append(env,
		"LARP_CACHE_DIR="+filepath.Join(root, "cache"),
		"LARP_DATA_DIR="+filepath.Join(root, "data"),
		"LARP_FRAME_RATE="+frameRate,
		"LARP_DLSS_PATH="+filepath.Join(bin, "dlss"),
		"LARP_FSR_PATH="+filepath.Join(bin, "fsr"),
		"LARP_DS_TRIGGERS=1",
		"LARP_PROMPTS=auto",
		"LARP_TRAINER=1",
		"NO_COLOR=1", // a plain log: no colour codes around levels and field names
	)
	if keepPipelines {
		env = append(env, "LARP_KEEP_GRAPHICS_PIPELINES=1")
	}
	return env
}

// ------------------------------------------------------------------ after a run

var reDeviceLost = regexp.MustCompile(`(?i)887A0005|887A0006|device was removed|DEVICE_REMOVED|DEVICE_HUNG`)

type RunReport struct {
	DeviceLost bool
	Waits      int
	// Resident is the last count of graphics pipelines in the card larp logged (0: none).
	Resident int
	// Foresight is how many pipelines FORESIGHT made in time for their first draw (its last line).
	Foresight int
}

// larp's log colours its levels and field names (ANSI escapes, `resident\x1b[0m\x1b[2m=\x1b[0m1626`):
// they are taken out before anything is read from it.
var reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// StripANSI takes the terminal colour codes out of a log text.
func StripANSI(s string) string { return reANSI.ReplaceAllString(s, "") }

var reResident = regexp.MustCompile(`in card \(ITZBINAR\).*?resident=(\d+)`)

var reForesight = regexp.MustCompile(`ITZBINAR FORESIGHT.*?ready_in_time=(\d+)`)

// ReadRunLog looks for a real loss of the GPU. larp's advisor lines name 0x887A0005 as a risk
// ("can cause ... Device Lost crashes") on every start: those are not a loss and are skipped.
func ReadRunLog(text string) RunReport {
	text = StripANSI(text)
	r := RunReport{Waits: strings.Count(text, "title threads waited for pipelines")}
	for _, line := range strings.Split(text, "\n") {
		if m := reResident.FindStringSubmatch(line); m != nil && !r.DeviceLost {
			r.Resident, _ = strconv.Atoi(m[1])
		}
		if m := reForesight.FindStringSubmatch(line); m != nil {
			r.Foresight, _ = strconv.Atoi(m[1])
		}
		l := strings.ToLower(line)
		if strings.Contains(l, "advisor") || strings.Contains(l, "can cause") || strings.Contains(l, "nv-profile") {
			continue
		}
		if reDeviceLost.MatchString(line) {
			r.DeviceLost = true
			break
		}
	}
	return r
}

var reHeapMiB = regexp.MustCompile(`shader heap\s+(\d+)\s*MiB`)

// HeapMiB reads the NVIDIA shader heap set for larp.exe from `larp.exe nv-profile` output:
// the MiB figure, 512 when a line says "not set"/"512 MiB", or 0 when it could not be read
// (no NVIDIA driver, or AMD/Intel: then there is no shader-heap crash to guard against).
func HeapMiB(out string) int {
	best := 0
	for _, line := range strings.Split(out, "\n") {
		if m := reHeapMiB.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			if n > best {
				best = n
			}
		} else if strings.Contains(line, "not set") {
			if best < 512 {
				best = 512
			}
		}
	}
	return best
}

// HeapGuardCeilingMB is the stream budget (MB) kept as a ceiling while the NVIDIA shader heap is
// at its 512 MiB default (admin not used): less streamed texture memory leaves VRAM headroom for
// the heap to grow, the documented non-admin way to avoid 0x887A0005 Device Lost.
const HeapGuardCeilingMB = 3000

// RecordHeapLoss keeps the shortest session (minutes, at least 1) that ended in a Device Lost
// while the heap was 512 MiB: the window the player has before the heap fills.
func RecordHeapLoss(cur, sessionMin int) int {
	if sessionMin < 1 {
		sessionMin = 1
	}
	if cur == 0 || sessionMin < cur {
		return sessionMin
	}
	return cur
}

// SafeRestartMin is when to save and restart to clear the heap: a few minutes before it filled.
func SafeRestartMin(lostMin int) int {
	m := lostMin - 5
	if m < 5 {
		m = 5
	}
	return m
}

// StabilityConsole prefers Series S for PLAY (auto) when the 512 MiB heap has already been lost:
// Series S fills the heap slower. autoOK is true only when the user left the console on auto.
//
// Since 4.7 it changes nothing (Series S's smaller textures were the price, and the smart LRU
// guards the heap); kept so the call sites read the same.
func StabilityConsole(console string, autoOK bool, heapMiB, heapLostMin int) (string, bool) {
	if false && autoOK && console == "series-x" && heapMiB > 0 && heapMiB < 1024 && heapLostMin > 0 {
		return "series-s", true
	}
	return console, false
}

// HeapSafeBudget lowers an auto budget to the ceiling while the shader heap is still 512 MiB.
// A budget the user set by hand (optStream not "auto"), or a raised/unknown heap, is left alone.
//
// Since 4.7 it lowers nothing: the shader heap holds shaders, not textures, and the smart LRU
// keeps it from filling; holding the textures' budget at 3000 MB only made them blurry.
func HeapSafeBudget(budget, optStream string, heapMiB int) (string, bool) {
	if true {
		return budget, false
	}
	cur := 1 << 30 // "default" is the game's own, well above the ceiling
	if budget != "default" {
		cur, _ = strconv.Atoi(budget)
	}
	if cur > HeapGuardCeilingMB {
		return strconv.Itoa(HeapGuardCeilingMB), true
	}
	return budget, false
}

// KeepDrawnEnv gives LARP_KEEP_DRAWN_PIPELINES for the option and the shader heap: "0" (do not
// keep earlier runs' pipelines resident) for off, and for auto while the heap is the 512 MiB
// default; "" (larp's default, keep them) otherwise. The reason is shown at the launch.
func KeepDrawnEnv(opt string, heapMiB int) (value string, why string) {
	switch opt {
	case "off":
		return "0", "off (options.ini)"
	case "on":
		return "", "on (options.ini)"
	}
	if heapMiB > 0 && heapMiB < 1024 {
		return "0", "off: shader heap is 512 MiB, keeping them all would fill it"
	}
	if heapMiB >= 1024 {
		return "", fmt.Sprintf("on: shader heap raised to %d MiB", heapMiB)
	}
	return "", "on (KRD's default)"
}

// EvictEnv gives LARP_EVICT_PIPELINES: "" (not set) unless larp.exe has the feature and the
// option, or auto with the heap at 512 MiB, asks for it.
// smart: larp.exe has the smart limit (ITZBINAR SMART LRU), which moves under the ceiling.
func EvictEnv(opt string, heapMiB int, capable, smart bool, ceiling int) string {
	if !capable || opt == "off" {
		return ""
	}
	best := strconv.Itoa(ceiling)
	if smart {
		best = "smart:" + best
	}
	switch {
	case opt == "smart":
		return best
	case opt != "auto":
		return opt
	case heapMiB > 0 && heapMiB < 1024:
		return best
	}
	return ""
}

// HotStartEnv gives LARP_HOT_PIPELINES: how many of the pipelines earlier runs drew most larp.exe
// keeps resident from the menu. "" (off) unless larp.exe has Hot Start and pipeline recycling is
// on (the recycling keeps the record, and gives them back if the heap gets full). auto: half the
// ceiling (below the smart limit's home, 80%), only while the heap is 512 MiB (a raised heap
// keeps every earlier pipeline anyway).
func HotStartEnv(opt string, heapMiB int, capable bool, evict string, ceiling int) string {
	if !capable || evict == "" || opt == "off" {
		return ""
	}
	// The limit larp.exe goes by: a number the options set wins over the learned ceiling.
	ceiling = EvictNumber(evict, ceiling)
	if opt != "auto" {
		n, _ := strconv.Atoi(opt)
		if n <= 0 {
			return ""
		}
		if max := ceiling * 4 / 5; n > max {
			n = max
		}
		return strconv.Itoa(n)
	}
	if !(heapMiB > 0 && heapMiB < 1024) {
		return ""
	}
	return strconv.Itoa(ceiling / 2)
}

// DisplayEnv: the game's window full screen at the start (borderless over the monitor) unless
// display = window, and Q / R for a controller player off with pad_keys = off.
func DisplayEnv(o Options) []string {
	var env []string
	if o.Display != "window" {
		env = append(env, "LARP_DISPLAY_MODE=borderless")
	}
	if o.PadKeys == "off" {
		env = append(env, "LARP_PAD_KEYS=0")
	}
	return env
}

// EvictNumber is the ceiling in a LARP_EVICT_PIPELINES value ("smart:9000", "9000"), else fallback.
func EvictNumber(evict string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimPrefix(evict, "smart:"))
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// ForesightEnv gives LARP_FORESIGHT: "1" when larp.exe has FORESIGHT and the option is not off,
// and either pipeline recycling is on (FORESIGHT makes ahead only under its limit) or the heap
// is raised (every pipeline is kept anyway); "" otherwise.
func ForesightEnv(opt string, capable bool, evict string, heapMiB int) string {
	if !capable || opt == "off" {
		return ""
	}
	if evict != "" || heapMiB >= 1024 {
		return "1"
	}
	return ""
}

// ExitText shows larp.exe's exit code, with its Windows meaning where it is a known one.
func ExitText(code int) string {
	u := uint32(code)
	names := map[uint32]string{
		0x887A0005: "DXGI_ERROR_DEVICE_REMOVED: the GPU was lost (Device Lost)",
		0x887A0006: "DXGI_ERROR_DEVICE_HUNG: the GPU stopped answering",
		0x887A0007: "DXGI_ERROR_DEVICE_RESET",
		0x887A0020: "DXGI_ERROR_DRIVER_INTERNAL_ERROR",
		0xC0000005: "access violation (a crash)",
		0xC0000409: "stack buffer overrun (a crash)",
		0xC0000374: "heap corruption (a crash)",
		0xC00000FD: "stack overflow (a crash)",
		0x80000003: "breakpoint / assert in the game",
	}
	if code == 0 {
		return "0 (ended normally)"
	}
	if n, ok := names[u]; ok {
		return fmt.Sprintf("0x%08X  %s", u, n)
	}
	if code < 0 || u > 0xFFFF {
		return fmt.Sprintf("0x%08X (%d)", u, code)
	}
	return fmt.Sprint(code)
}

// QuitAfterPreload tells a run that larp ended by itself after building the cached pipelines.
func QuitAfterPreload(text string) bool { return strings.Contains(text, "preload done, leaving") }

// SaneVramMB picks the video memory to trust: DXGI's, unless the driver's own registry figure
// is known and DXGI's is far above it.
func SaneVramMB(dxgiMB, regMB uint64) uint64 {
	if regMB > 0 && (dxgiMB == 0 || dxgiMB > regMB*3/2) {
		return regMB
	}
	return dxgiMB
}

func NextCut(cur int, r RunReport) int {
	if !r.DeviceLost {
		return cur
	}
	cur += 15
	if cur > 40 {
		cur = 40
	}
	return cur
}

// ------------------------------------------------------------------ saved state

type State struct {
	Driver      string `json:"driver,omitempty"`
	GPU         string `json:"gpu,omitempty"`
	BudgetCut   int    `json:"budget_cut,omitempty"`
	NvHeap      int    `json:"nv_heap,omitempty"`
	Prebuilt    string `json:"prebuilt,omitempty"` // when the pre-build last ran and what it gave
	Schema      int    `json:"schema,omitempty"`
	HeapLostMin int    `json:"heap_lost_min,omitempty"` // shortest minutes to a Device Lost at a 512 MiB heap
	// HeapLostPipes is the fewest pipelines in the card when a Device Lost came (from larp's log).
	HeapLostPipes int `json:"heap_lost_pipes,omitempty"`
	// LostPipes are the pipelines in the card at the last LostPipesKept Device Losts (512 MiB heap).
	LostPipes []int `json:"lost_pipes,omitempty"`
	// EvictHeal is what clean sessions since the last Device Lost added to the learned ceiling.
	EvictHeal int `json:"evict_heal,omitempty"`
	// CleanRuns counts clean sessions of HealMinutes or more since the last Device Lost.
	CleanRuns int `json:"clean_runs,omitempty"`
	// GameSettings is the game_settings recipe last written into the game's settings.ini.
	GameSettings string `json:"game_settings,omitempty"`
}

// EvictCeilingDefault is the smart LRU's ceiling at a 512 MiB heap before any crash taught a
// better one: a run fills about 300 pipelines a minute, and Device Lost came near 38 minutes.
const EvictCeilingDefault = 12000

// EvictFloor is the lowest learned ceiling: under it, the LRU gives back so much that the
// pipelines are made again and again (drops), and the crashes seen came above it.
const EvictFloor = 4000

// EvictHealStep is what a clean session (HealMinutes or more, no Device Lost) adds back to the
// learned ceiling, towards EvictCeilingDefault: one crash does not keep the limit low for good.
const (
	EvictHealStep = 500
	HealMinutes   = 20
	LostPipesKept = 3
)

// EvictCeiling is the ceiling one crash count teaches: three quarters of the pipelines in the card
// at it (rounded down to 500), between EvictFloor and EvictCeilingDefault; the default for 0.
func EvictCeiling(lostPipes int) int {
	if lostPipes <= 0 {
		return EvictCeilingDefault
	}
	c := lostPipes * 3 / 4 / 500 * 500
	return min(max(c, EvictFloor), EvictCeilingDefault)
}

func medianInt(v []int) int {
	s := append([]int(nil), v...)
	sort.Ints(s)
	return s[len(s)/2]
}

// EvictCeilingNow is the smart LRU's ceiling the sessions taught: from the median of the last
// crashes' counts (one odd crash does not decide it), raised by the clean sessions since.
func (s State) EvictCeilingNow() int {
	samples := s.LostPipes
	if len(samples) == 0 && s.HeapLostPipes > 0 {
		samples = []int{s.HeapLostPipes}
	}
	if len(samples) == 0 {
		return EvictCeilingDefault
	}
	return min(EvictCeiling(medianInt(samples))+s.EvictHeal, EvictCeilingDefault)
}

// LearnHeap takes a session at the 512 MiB heap into the learning: a Device Lost adds its count
// (and ends the healing); a clean session of HealMinutes or more raises the ceiling a step.
func (s *State) LearnHeap(deviceLost bool, resident, minutes int) {
	if deviceLost {
		if resident > 0 {
			s.LostPipes = append(s.LostPipes, resident)
			if len(s.LostPipes) > LostPipesKept {
				s.LostPipes = s.LostPipes[len(s.LostPipes)-LostPipesKept:]
			}
		}
		s.EvictHeal, s.CleanRuns = 0, 0
		return
	}
	if minutes < HealMinutes || (len(s.LostPipes) == 0 && s.HeapLostPipes == 0) {
		return
	}
	s.CleanRuns++
	if s.EvictCeilingNow() < EvictCeilingDefault {
		s.EvictHeal += EvictHealStep
	}
}

// RecordHeapPipes keeps the fewest pipelines (0: unknown) a Device Lost came at.
func RecordHeapPipes(cur, resident int) int {
	if resident <= 0 {
		return cur
	}
	if cur == 0 || resident < cur {
		return resident
	}
	return cur
}

func LoadState(path string) State {
	var s State
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// stateSchema 25: before it, a larp advisor line was read as a GPU loss and cut the stream
// budget for nothing; that learned cut is dropped once. 26: the one crash count kept before
// becomes the first of LostPipes.
const stateSchema = 26

func MigrateState(path string) State {
	s := LoadState(path)
	if s.Schema < stateSchema {
		if s.Schema < 25 {
			s.BudgetCut = 0
		}
		if len(s.LostPipes) == 0 && s.HeapLostPipes > 0 {
			s.LostPipes = []int{s.HeapLostPipes}
		}
		s.Schema = stateSchema
		_ = SaveState(path, s)
	}
	return s
}

func SaveState(path string, s State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(path, b, 0o644)
}

// ------------------------------------------------------------------ files

type CacheStats struct {
	Files int
	MB    int
}

func GetCacheStats(dir string) CacheStats {
	var files int
	var bytes int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			files++
			if info, e := d.Info(); e == nil {
				bytes += info.Size()
			}
		}
		return nil
	})
	return CacheStats{files, int(bytes / (1 << 20))}
}

func IsGameDir(d string) bool {
	if d == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(d, TitleExe))
	return err == nil && !st.IsDir()
}

var skipDirs = regexp.MustCompile(`(?i)^(windows|\$recycle\.bin|system volume information|recovery|perflogs|programdata|\$windows\.~bt|\$windows\.~ws|winsxs)$`)

// FindGame looks for the game folder under the roots, breadth first, maxDepth folders deep.
func FindGame(roots []string, maxDepth int) string {
	level := roots
	for depth := 0; depth <= maxDepth && len(level) > 0; depth++ {
		var next []string
		for _, d := range level {
			if IsGameDir(d) {
				return d
			}
			if depth == maxDepth {
				continue
			}
			ents, err := os.ReadDir(d)
			if err != nil {
				continue
			}
			for _, e := range ents {
				if e.IsDir() && !skipDirs.MatchString(e.Name()) {
					next = append(next, filepath.Join(d, e.Name()))
				}
			}
		}
		level = next
	}
	return ""
}

// FindShaderArchives lists every shaders.rpf under the game folder (any case, any depth).
func FindShaderArchives(game string) []string {
	var out []string
	_ = filepath.WalkDir(game, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.EqualFold(d.Name(), "shaders.rpf") {
			out = append(out, path)
		}
		return nil
	})
	return out
}

var reDecoded = regexp.MustCompile(`decoded programs\s+(\d+)`)

// DecodedPrograms reads the count of programs from larp.exe shader-info output; 0 when absent.
func DecodedPrograms(text string) int {
	m := reDecoded.FindAllStringSubmatch(text, -1)
	n := 0
	for _, x := range m {
		v, _ := strconv.Atoi(x[1])
		n += v
	}
	return n
}

// LineOutcome sorts one line of larp.exe translate output: 1 done, -1 failed, 0 neither.
func LineOutcome(line string) int {
	l := strings.ToLower(line)
	switch {
	case strings.Contains(l, "does not translate") || strings.Contains(l, "not translated") ||
		strings.Contains(l, "refused") || strings.Contains(l, "error") || strings.Contains(l, "failed"):
		return -1
	case strings.Contains(l, "translated") || strings.Contains(l, " ok") || strings.Contains(l, "made") ||
		strings.Contains(l, "cached") || strings.Contains(l, "from the cache"):
		return 1
	}
	return 0
}

// ReadGameDirFile reads game-dir.txt as configure.ps1 wrote it (UTF-8, maybe with a BOM, maybe quoted).
func ReadGameDirFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(strings.TrimSpace(s), `"`)
}

// LayerName is the game layer's name where the player sees it, and LayerExe its program in bin:
// KRD, ITZBINAR's build of larp (GPL-3.0-or-later; the licences and the About page name larp).
const (
	LayerName = "KRD"
	LayerExe  = "KRD.exe"
	// legacyExe is the game layer's file name before 5.2: bin\larp.exe (and bin\larp-*.exe).
	legacyExe = "larp.exe"
)

// FindRoot finds the ITZBINAR folder (the one holding bin\KRD.exe, or bin\larp.exe before 5.2)
// from the folder this program is in.
func FindRoot(exeDir string) (string, error) {
	for _, d := range []string{exeDir, filepath.Dir(exeDir)} {
		for _, name := range []string{LayerExe, legacyExe} {
			if st, err := os.Stat(filepath.Join(d, "bin", name)); err == nil && !st.IsDir() {
				return d, nil
			}
		}
	}
	return "", fmt.Errorf("bin\\%s is not next to this program: put ITZBINAR.exe in the ITZBINAR folder (the one with the bin folder)", LayerExe)
}

// MigrateLayerName renames the game layer's files of before 5.2 in bin: larp.exe to KRD.exe and
// larp-<name>.exe to KRD-<name>.exe, each only where the new name is free (nothing is replaced
// or deleted). It gives what it renamed.
func MigrateLayerName(bin string) []string {
	ents, err := os.ReadDir(bin)
	if err != nil {
		return nil
	}
	var done []string
	for _, e := range ents {
		n := e.Name()
		lower := strings.ToLower(n)
		if e.IsDir() || !strings.HasSuffix(lower, ".exe") {
			continue
		}
		var to string
		switch {
		case lower == legacyExe:
			to = LayerExe
		case strings.HasPrefix(lower, "larp-"):
			to = LayerName + n[len("larp"):]
		default:
			continue
		}
		if _, err := os.Stat(filepath.Join(bin, to)); !errors.Is(err, os.ErrNotExist) {
			continue
		}
		if os.Rename(filepath.Join(bin, n), filepath.Join(bin, to)) == nil {
			done = append(done, n+" -> "+to)
		}
	}
	return done
}

var (
	reLayerURL    = regexp.MustCompile(`\S*github\.com/\S*`)
	reLayerModule = regexp.MustCompile(`\blarp_([a-z0-9_]+)`)
	reLayerWord   = regexp.MustCompile(`(?i)\blarp(city)?\b`)
)

// DisplayLayer is a log line as the window shows it: the game layer called KRD (larp, LarpCity,
// larp.exe, larp_gpu::host as krd_gpu::host). Web addresses and LARP_ variables (names to set)
// stay as they are; the log file itself is not changed.
func DisplayLayer(line string) string {
	var b strings.Builder
	last := 0
	for _, m := range reLayerURL.FindAllStringIndex(line, -1) {
		b.WriteString(displayLayerPart(line[last:m[0]]))
		b.WriteString(line[m[0]:m[1]])
		last = m[1]
	}
	b.WriteString(displayLayerPart(line[last:]))
	return b.String()
}

func displayLayerPart(s string) string {
	s = reLayerModule.ReplaceAllString(s, "krd_$1")
	return reLayerWord.ReplaceAllString(s, LayerName)
}

// ExeHas tells whether the file holds the text (larp.exe names its LARP_ variables in plain ASCII).
func ExeHas(path, text string) bool {
	b, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(b), text)
}

// PlayThreadsEnv gives LARP_PIPELINE_PLAY_THREADS: "" (larp's own count) for auto and max or
// when larp.exe lacks the feature. auto was medium in 4.2-4.3: fewer shader threads in play made
// new places' shaders later (more hitches, objects drawn late), so it is larp's own count again.
func PlayThreadsEnv(opt string, capable bool) string {
	if !capable || opt == "max" || opt == "auto" {
		return ""
	}
	return opt
}
