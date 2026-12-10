//go:build windows

// ITZBINAR's window: drawn by the launcher itself with GDI+ and GDI (no HTML, no browser). Every
// frame is painted into a bitmap and copied to the window at once (no flicker). The pages are
// laid out left to right and mirrored for Kurdish and Arabic (right to left), and every
// clickable thing is remembered where it was drawn.
package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const wndClass = "ITZBINAR.Window"

// Colours (ARGB) of the ITZBINAR look.
var (
	kBg     = argb(255, 6, 10, 19)
	kBg2    = argb(255, 10, 16, 32)
	kPanel  = argb(255, 13, 21, 40)
	kPanel2 = argb(255, 17, 27, 51)
	kSide   = argb(255, 9, 14, 28)
	kLine   = argb(40, 120, 160, 255)
	kLine2  = argb(70, 120, 160, 255)
	kText   = argb(255, 232, 237, 247)
	kMuted  = argb(255, 138, 151, 180)
	kDim    = argb(255, 93, 106, 134)
	kCyan   = argb(255, 0, 212, 255)
	kViolet = argb(255, 150, 80, 255)
	kGreen  = argb(255, 62, 224, 143)
	kAmber  = argb(255, 255, 190, 70)
	kRed    = argb(255, 255, 92, 108)
	kWhite  = argb(255, 255, 255, 255)
)

// ui is the window's whole state; only the window's thread touches it (others post wmRefresh).
type ui struct {
	g      *gui
	hwnd   uintptr
	w, h   int // client size, pixels
	dpi    float64
	lang   string
	page   string
	scroll int
	maxScr int
	hover  int // index of the hot spot under the mouse, -1 none
	mouse  wPoint
	spots  []spot
	toasts []toast
	fonts  map[string]uintptr
	icon   uintptr

	ticks int

	mu   sync.Mutex
	snap *uiSnap
	logL []string
}

type spot struct {
	r        wRect
	onClick  func()
	disabled bool
}

type toast struct {
	text  string
	bad   bool
	until time.Time
}

// uiSnap is what the pages show, gathered off the window's thread.
type uiSnap struct {
	Version  string
	HW       Hardware
	Prof     Profile
	Heap     int
	Game     string
	Cache    CacheStats
	Opt      Options
	OptErr   string
	St       State
	Evict    bool
	Smart    bool
	Hot      bool
	Fore     bool
	Layers   []LarpExe
	Mods     []Mod
	Backups  []Backup
	Sessions []SessionResult
	FreeMB   uint64
	Run      *runState
	Last     *SessionResult
	Op       *opState
}

const wmRefresh = wmApp + 1

var theUI *ui

// pages, in the sidebar's order, with their Segoe MDL2 Assets glyphs.
var uiPages = []struct{ id, glyph string }{
	{"home", ""}, {"settings", ""}, {"sessions", ""}, {"cache", ""},
	{"layer", ""}, {"mods", ""}, {"tools", ""}, {"logs", ""}, {"about", ""},
}

// startGUI opens ITZBINAR's window and returns when it is closed.
func (p paths) startGUI() error {
	if p.otherWindow() {
		return nil
	}
	pSetProcessDpiAwarenessCtx.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	gdipStart()
	g := &gui{p: p, quit: make(chan struct{}), start: time.Now()}
	u := &ui{g: g, page: "home", hover: -1, fonts: map[string]uintptr{}, dpi: 1}
	theUI = u
	u.lang = u.pickLang()

	inst, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512) // IDC_ARROW
	u.icon = loadAppIcon()
	wc := wndClassEx{Style: 0x3, WndProc: syscall.NewCallback(wndProc), Instance: inst, Cursor: cursor,
		Icon: u.icon, IconSm: u.icon, ClassName: u16(wndClass)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("the window class: %v", err)
	}
	sw, _, _ := pGetSystemMetrics.Call(0)
	sh, _, _ := pGetSystemMetrics.Call(1)
	w, h := min(int(sw)*9/10, 1320), min(int(sh)*9/10, 860)
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(u16(wndClass))), uintptr(unsafe.Pointer(u16("ITZBINAR"))),
		0x00CF0000|0x10000000, // WS_OVERLAPPEDWINDOW | WS_VISIBLE
		uintptr((int(sw)-w)/2), uintptr((int(sh)-h)/2), uintptr(w), uintptr(h), 0, 0, inst, 0)
	if hwnd == 0 {
		return fmt.Errorf("the window: %v", err)
	}
	u.hwnd = hwnd
	dark := int32(1)
	pDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4) // immersive dark title bar
	if d, _, _ := pGetDpiForWindow.Call(hwnd); d > 0 {
		u.dpi = float64(d) / 96
	}
	pShowWindowW.Call(hwnd, 5)
	hideConsole()
	pSetTimer.Call(hwnd, 1, 1000, 0)
	go u.gather(true)

	var m wMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

// otherWindow: an ITZBINAR window already open is brought forward; true if so.
func (p paths) otherWindow() bool {
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(u16(wndClass))), 0)
	if h == 0 {
		return false
	}
	if ic, _, _ := pIsIconic.Call(h); ic != 0 {
		pShowWindowW.Call(h, 9) // SW_RESTORE
	}
	pSetForegroundWindow.Call(h)
	return true
}

// loadAppIcon makes the window's icon from the embedded ITZBINAR.ico (its 48 px image).
func loadAppIcon() uintptr {
	b := appIcon
	if len(b) < 6 {
		return 0
	}
	n := int(b[4]) | int(b[5])<<8
	best, bestSize := -1, 0
	for i := 0; i < n && 6+16*i+16 <= len(b); i++ {
		e := b[6+16*i:]
		size := int(e[0])
		if size == 0 {
			size = 256
		}
		if best < 0 || (size >= 32 && (bestSize < 32 || size < bestSize)) || (bestSize < 32 && size > bestSize) {
			best, bestSize = i, size
		}
	}
	if best < 0 {
		return 0
	}
	e := b[6+16*best:]
	ln := int(e[8]) | int(e[9])<<8 | int(e[10])<<16 | int(e[11])<<24
	off := int(e[12]) | int(e[13])<<8 | int(e[14])<<16 | int(e[15])<<24
	if off+ln > len(b) {
		return 0
	}
	img := b[off : off+ln]
	h, _, _ := pCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&img[0])), uintptr(ln), 1, 0x00030000, uintptr(bestSize), uintptr(bestSize), 0)
	return h
}

func (u *ui) pickLang() string {
	if o, err := u.g.p.options(); err == nil && o.Language != "" && o.Language != "auto" {
		return o.Language
	}
	return localeLang()
}

// localeLang is the window's language from Windows' own: Kurdish, Arabic, else English.
func localeLang() string {
	buf := make([]uint16, 85)
	pGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), 85)
	l := strings.ToLower(syscall.UTF16ToString(buf))
	switch {
	case strings.HasPrefix(l, "ckb"), strings.HasPrefix(l, "ku"):
		return "ckb"
	case strings.HasPrefix(l, "ar"):
		return "ar"
	}
	return "en"
}

func (u *ui) rtl() bool { return u.lang != "en" }

// t is a text in the window's language (English where a word is missing), {name}s filled.
func (u *ui) t(key string, args ...any) string {
	s, ok := uiText[u.lang][key]
	if !ok {
		if s, ok = uiText["en"][key]; !ok {
			s = key
		}
	}
	for i := 0; i+1 < len(args); i += 2 {
		s = strings.ReplaceAll(s, "{"+fmt.Sprint(args[i])+"}", fmt.Sprint(args[i+1]))
	}
	return s
}

// gather reads what the pages show (heavy: also the cache's size and the hardware) and asks
// the window to draw again.
var hwOnce sync.Once
var hwCached Hardware

func (u *ui) gather(heavy bool) {
	g, p := u.g, u.g.p
	u.mu.Lock()
	old := u.snap
	u.mu.Unlock()
	s := &uiSnap{Version: Version}
	if old != nil && !heavy {
		*s = *old
	} else {
		hwOnce.Do(func() { hwCached = detectHardware() })
		s.HW = hwCached
		s.Prof = PickProfile(s.HW)
		s.Heap = p.heapMiB()
		s.Cache = GetCacheStats(p.cache)
		s.FreeMB = freeBytes(p.root) >> 20
		s.Layers = ListLarpExes(p.bin)
		s.Mods = ListMods(filepath.Join(p.root, "mods"))
		s.Backups = ListBackups(p.backupsDir())
		s.Evict, s.Smart = ExeHas(p.exe, "LARP_EVICT_PIPELINES"), ExeHas(p.exe, "ITZBINAR SMART LRU")
		s.Hot, s.Fore = ExeHas(p.exe, "LARP_HOT_PIPELINES"), ExeHas(p.exe, "LARP_FORESIGHT")
	}
	opt, err := p.options()
	s.Opt, s.OptErr = opt, ""
	if err != nil {
		s.OptErr = err.Error()
	}
	s.St = MigrateState(p.state)
	s.Game = ReadGameDirFile(p.gameFile)
	if !IsGameDir(s.Game) {
		s.Game = ""
	}
	ss := LoadSessions(filepath.Join(p.data, "itzbinar-sessions.json"))
	if len(ss) > 40 {
		ss = ss[len(ss)-40:]
	}
	s.Sessions = ss
	g.mu.Lock()
	if g.run != nil {
		r := *g.run
		s.Run = &r
	} else {
		s.Run = nil
	}
	if g.last != nil {
		l := *g.last
		s.Last = &l
	}
	if g.op != nil {
		o := *g.op
		o.Done, o.Total = g.op.pr.Done.Load(), g.op.pr.Total.Load()
		s.Op = &o
	} else {
		s.Op = nil
	}
	g.mu.Unlock()
	u.mu.Lock()
	u.snap = s
	u.mu.Unlock()
	pPostMessageW.Call(u.hwnd, wmRefresh, 0, 0)
}

func (u *ui) invalidate() { pInvalidateRect.Call(u.hwnd, 0, 0) }

// act runs a request of the launcher's; its error, or okMsg, shows as a toast.
func (u *ui) act(name string, in map[string]any, okMsg string) {
	if in == nil {
		in = map[string]any{}
	}
	_, err := u.g.api(name, in)
	if err != nil {
		u.toast(err.Error(), true)
	} else if okMsg != "" {
		u.toast(okMsg, false)
	}
	go u.gather(true)
}

func (u *ui) toast(text string, bad bool) {
	u.toasts = append(u.toasts, toast{text: text, bad: bad, until: time.Now().Add(4200 * time.Millisecond)})
	u.invalidate()
}

func (u *ui) confirm(title, text string) bool {
	flags := uintptr(0x1 | 0x20) // MB_OKCANCEL | MB_ICONQUESTION
	if u.rtl() {
		flags |= 0x00100000 | 0x00080000 // MB_RTLREADING | MB_RIGHT
	}
	r, _, _ := pMessageBoxW.Call(u.hwnd, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16(title))), flags)
	return r == 1
}

// choose shows a menu of choices under the mouse; the one picked, or -1.
func (u *ui) choose(labels []string, current int) int {
	m, _, _ := pCreatePopupMenu.Call()
	defer pDestroyMenu.Call(m)
	for i, l := range labels {
		flags := uintptr(0)
		if i == current {
			flags |= 0x8 // MF_CHECKED
		}
		pAppendMenuW.Call(m, flags, uintptr(i+1), uintptr(unsafe.Pointer(u16(l))))
	}
	pt := u.mouse
	pClientToScreen.Call(u.hwnd, uintptr(unsafe.Pointer(&pt)))
	flags := uintptr(0x100 | 0x2) // TPM_RETURNCMD | TPM_RIGHTBUTTON
	if u.rtl() {
		flags |= 0x8000 | 0x8 // TPM_LAYOUTRTL | TPM_RIGHTALIGN
	}
	r, _, _ := pTrackPopupMenuEx.Call(m, flags, uintptr(pt.X), uintptr(pt.Y), u.hwnd, 0)
	return int(r) - 1
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	u := theUI
	if u == nil || (u.hwnd != 0 && hwnd != u.hwnd) {
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	if u.hwnd == 0 {
		u.hwnd = hwnd
	}
	switch msg {
	case wmPaint:
		u.paint()
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		u.w, u.h = int(lp&0xFFFF), int(lp>>16&0xFFFF)
		u.invalidate()
		return 0
	case wmDpiChanged:
		u.dpi = float64(wp&0xFFFF) / 96
		u.dropFonts()
		r := (*wRect)(unsafe.Pointer(lp))
		pSetWindowPos.Call(hwnd, 0, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), 0x14)
		return 0
	case wmGetMinMaxInfo:
		mm := (*minMaxInfo)(unsafe.Pointer(lp))
		mm.MinTrackSize = wPoint{int32(u.px(980)), int32(u.px(640))}
		return 0
	case wmTimer:
		go u.gather(false)
		if u.ticks++; u.ticks%10 == 0 {
			go u.gather(true)
		}
		return 0
	case wmRefresh:
		u.invalidate()
		return 0
	case wmMouseMove:
		u.mouse = wPoint{int32(int16(lp & 0xFFFF)), int32(int16(lp >> 16 & 0xFFFF))}
		tm := trackMouse{Flags: 2, Track: hwnd}
		tm.Size = uint32(unsafe.Sizeof(tm))
		pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tm)))
		if h := u.hit(); h != u.hover {
			u.hover = h
			u.invalidate()
		}
		return 0
	case wmMouseLeave:
		if u.hover != -1 {
			u.hover = -1
			u.invalidate()
		}
		return 0
	case wmSetCursor:
		if lp&0xFFFF == 1 && u.hover >= 0 && !u.spots[u.hover].disabled {
			c, _, _ := pLoadCursorW.Call(0, 32649) // IDC_HAND
			pSetCursor.Call(c)
			return 1
		}
	case wmLButtonUp:
		u.mouse = wPoint{int32(int16(lp & 0xFFFF)), int32(int16(lp >> 16 & 0xFFFF))}
		if h := u.hit(); h >= 0 && !u.spots[h].disabled && u.spots[h].onClick != nil {
			u.spots[h].onClick()
			u.invalidate()
		}
		return 0
	case wmMouseWheel:
		d := int(int16(wp >> 16))
		u.scroll = max(0, min(u.maxScr, u.scroll-d*u.px(60)/120))
		u.invalidate()
		return 0
	case wmClose:
		if u.g.running() {
			u.toast(u.t("closeGame"), true)
			return 0
		}
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func (u *ui) hit() int {
	for i := len(u.spots) - 1; i >= 0; i-- {
		r := u.spots[i].r
		if u.mouse.X >= r.L && u.mouse.X < r.R && u.mouse.Y >= r.T && u.mouse.Y < r.B {
			return i
		}
	}
	return -1
}

func (u *ui) px(v int) int { return int(float64(v)*u.dpi + 0.5) }

// ------------------------------------------------------------------ the painter

// pnt draws one frame into a memory bitmap: rectangles are given left to right in pixels and
// mirrored for right-to-left languages.
type pnt struct {
	u   *ui
	dc  uintptr
	w   int
	rtl bool
}

func (u *ui) font(name string, size int, bold bool) uintptr {
	key := fmt.Sprintf("%s/%d/%v", name, size, bold)
	if f, ok := u.fonts[key]; ok {
		return f
	}
	weight := 400
	if bold {
		weight = 700
	}
	f, _, _ := pCreateFontW.Call(uintptr(uint32(-int32(u.px(size)))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u16(name))))
	// (A negative height asks for the character height; CLEARTYPE_QUALITY.)
	u.fonts[key] = f
	return f
}

func (u *ui) dropFonts() {
	for k, f := range u.fonts {
		pDeleteObject.Call(f)
		delete(u.fonts, k)
	}
}

func (q *pnt) mx(x, w int) int {
	if q.rtl {
		return q.w - x - w
	}
	return x
}

func (q *pnt) rect(x, y, w, h int) wRect {
	x = q.mx(x, w)
	return wRect{int32(x), int32(y), int32(x + w), int32(y + h)}
}

// gfx gives a GDI+ drawing on the frame, smoothed.
func (q *pnt) gfx() uintptr {
	var g uintptr
	pGdipCreateFromHDC.Call(q.dc, uintptr(unsafe.Pointer(&g)))
	pGdipSetSmoothingMode.Call(g, 4)
	pGdipSetPixelOffsetMode.Call(g, 4)
	return g
}

func roundPath(x, y, w, h, r int) uintptr {
	var path uintptr
	pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	r = min(r, w/2, h/2)
	d := 2 * r
	if r <= 0 {
		pGdipAddPathArcI.Call(path, uintptr(x), uintptr(y), 1, 1, f32(180), f32(0))
		pGdipAddPathArcI.Call(path, uintptr(x+w-1), uintptr(y), 1, 1, f32(270), f32(0))
		pGdipAddPathArcI.Call(path, uintptr(x+w-1), uintptr(y+h-1), 1, 1, f32(0), f32(0))
		pGdipAddPathArcI.Call(path, uintptr(x), uintptr(y+h-1), 1, 1, f32(90), f32(0))
	} else {
		pGdipAddPathArcI.Call(path, uintptr(x), uintptr(y), uintptr(d), uintptr(d), f32(180), f32(90))
		pGdipAddPathArcI.Call(path, uintptr(x+w-d), uintptr(y), uintptr(d), uintptr(d), f32(270), f32(90))
		pGdipAddPathArcI.Call(path, uintptr(x+w-d), uintptr(y+h-d), uintptr(d), uintptr(d), f32(0), f32(90))
		pGdipAddPathArcI.Call(path, uintptr(x), uintptr(y+h-d), uintptr(d), uintptr(d), f32(90), f32(90))
	}
	pGdipClosePathFigure.Call(path)
	return path
}

// box fills a rounded rectangle: one colour, or a gradient from c1 to c2 (left to right, or top
// to bottom with vertical), with an outline if border is not 0.
func (q *pnt) box(x, y, w, h, r int, c1, c2 uint32, vertical bool, border uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	rc := q.rect(x, y, w, h)
	g := q.gfx()
	defer pGdipDeleteGraphics.Call(g)
	path := roundPath(int(rc.L), int(rc.T), w, h, r)
	defer pGdipDeletePath.Call(path)
	var br uintptr
	if c1 == c2 {
		pGdipCreateSolidFill.Call(uintptr(c1), uintptr(unsafe.Pointer(&br)))
	} else {
		a, b := wPoint{rc.L, rc.T}, wPoint{rc.R, rc.T}
		if vertical {
			b = wPoint{rc.L, rc.B}
		} else if q.rtl {
			a, b = b, a
		}
		pGdipCreateLineBrushI.Call(uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&b)), uintptr(c1), uintptr(c2), 0, uintptr(unsafe.Pointer(&br)))
	}
	pGdipFillPath.Call(g, br, path)
	pGdipDeleteBrush.Call(br)
	if border != 0 {
		var pen uintptr
		pGdipCreatePen1.Call(uintptr(border), f32(float64(q.u.px(1))), 2, uintptr(unsafe.Pointer(&pen)))
		pGdipDrawPath.Call(g, pen, path)
		pGdipDeletePen.Call(pen)
	}
}

// glow paints a soft round light (the hero's violet glow).
func (q *pnt) glow(cx, cy, r int, c uint32) {
	g := q.gfx()
	defer pGdipDeleteGraphics.Call(g)
	x := q.mx(cx-r, 2*r)
	var path uintptr
	pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	defer pGdipDeletePath.Call(path)
	pGdipAddPathEllipseI.Call(path, uintptr(x), uintptr(cy-r), uintptr(2*r), uintptr(2*r))
	var br uintptr
	pGdipCreatePathGradientI.Call(path, uintptr(unsafe.Pointer(&br)))
	pGdipSetPathGradientCenterColor.Call(br, uintptr(c))
	edge := c & 0x00FFFFFF
	n := int32(1)
	pGdipSetPathGradientSurroundColorsWithCount.Call(br, uintptr(unsafe.Pointer(&edge)), uintptr(unsafe.Pointer(&n)))
	pGdipFillPath.Call(g, br, path)
	pGdipDeleteBrush.Call(br)
}

func (q *pnt) line(x, y, w int, c uint32) {
	q.box(x, y, w, q.u.px(1), 0, c, c, false, 0)
}

func (q *pnt) dot(cx, cy, r int, c uint32) {
	g := q.gfx()
	defer pGdipDeleteGraphics.Call(g)
	var br uintptr
	pGdipCreateSolidFill.Call(uintptr(c), uintptr(unsafe.Pointer(&br)))
	x := q.mx(cx-r, 2*r)
	pGdipFillEllipseI.Call(g, br, uintptr(x), uintptr(cy-r), uintptr(2*r), uintptr(2*r))
	pGdipDeleteBrush.Call(br)
}

// Text alignment.
const (
	aStart = iota
	aEnd
	aCenter
)

const (
	dtLeft        = 0x0
	dtCenter      = 0x1
	dtRight       = 0x2
	dtVCenter     = 0x4
	dtWordBreak   = 0x10
	dtSingleLine  = 0x20
	dtNoClip      = 0x100
	dtCalcRect    = 0x400
	dtNoPrefix    = 0x800
	dtEndEllipsis = 0x8000
	dtRTLReading  = 0x20000
)

func (q *pnt) dtFlags(align int, wrap, ltrText bool) uintptr {
	f := uintptr(dtNoPrefix)
	if wrap {
		f |= dtWordBreak
	} else {
		f |= dtSingleLine | dtVCenter | dtEndEllipsis
	}
	start, end := uintptr(dtLeft), uintptr(dtRight)
	if q.rtl {
		start, end = end, start
		if !ltrText {
			f |= dtRTLReading
		}
	}
	switch align {
	case aStart:
		f |= start
	case aEnd:
		f |= end
	default:
		f |= dtCenter
	}
	return f
}

// text draws s in the box (one line, vertically centred, cut with … if long; or wrapped).
func (q *pnt) text(s string, x, y, w, h int, font uintptr, c uint32, align int, wrap, ltrText bool) {
	if s == "" || w <= 0 {
		return
	}
	// Only text with Arabic-script letters reads right to left (numbers, units, names stay in order).
	ltrText = ltrText || !hasArabic(s)
	rc := q.rect(x, y, w, h)
	pSelectObject.Call(q.dc, font)
	pSetTextColor.Call(q.dc, colorref(c))
	pSetBkMode.Call(q.dc, 1)
	b := syscall.StringToUTF16(s)
	pDrawTextW.Call(q.dc, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)-1), uintptr(unsafe.Pointer(&rc)), q.dtFlags(align, wrap, ltrText))
}

func hasArabic(s string) bool {
	for _, r := range s {
		if r >= 0x0600 && r <= 0x06FF || r >= 0x0750 && r <= 0x077F || r >= 0xFB50 && r <= 0xFEFF {
			return true
		}
	}
	return false
}

// measure gives the size s takes: one line, or wrapped to w.
func (q *pnt) measure(s string, font uintptr, w int, wrap bool) (int, int) {
	if s == "" {
		return 0, 0
	}
	rc := wRect{0, 0, int32(w), 0}
	pSelectObject.Call(q.dc, font)
	b := syscall.StringToUTF16(s)
	f := uintptr(dtCalcRect | dtNoPrefix)
	if wrap {
		f |= dtWordBreak
	} else {
		f |= dtSingleLine
	}
	if q.rtl && hasArabic(s) {
		f |= dtRTLReading
	}
	pDrawTextW.Call(q.dc, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)-1), uintptr(unsafe.Pointer(&rc)), f)
	return int(rc.R - rc.L), int(rc.B - rc.T)
}

// gradText draws big text filled with the ITZBINAR gradient (the brand).
func (q *pnt) gradText(s string, x, y, size int, bold bool) int {
	g := q.gfx()
	defer pGdipDeleteGraphics.Call(g)
	var fam uintptr
	pGdipCreateFontFamilyName.Call(uintptr(unsafe.Pointer(u16("Segoe UI Black"))), 0, uintptr(unsafe.Pointer(&fam)))
	if fam == 0 {
		pGdipCreateFontFamilyName.Call(uintptr(unsafe.Pointer(u16("Segoe UI"))), 0, uintptr(unsafe.Pointer(&fam)))
	}
	if fam == 0 {
		return 0
	}
	defer pGdipDeleteFontFamily.Call(fam)
	var path uintptr
	pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	defer pGdipDeletePath.Call(path)
	style := 0
	if bold {
		style = 1
	}
	lay := wRect{0, 0, 4000, int32(size * 2)}
	b := syscall.StringToUTF16(s)
	pGdipAddPathStringI.Call(path, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)-1), fam, uintptr(style), f32(float64(size)),
		uintptr(unsafe.Pointer(&wRect{0, 0, lay.R, lay.B})), 0)
	var bounds struct{ X, Y, W, H int32 }
	pGdipGetPathWorldBoundsI.Call(path, uintptr(unsafe.Pointer(&bounds)), 0, 0)
	// Move the path to its place (a fresh one at the offset, as GDI+ paths are built in place).
	pGdipDeletePath.Call(path)
	pGdipCreatePath.Call(0, uintptr(unsafe.Pointer(&path)))
	dx := q.mx(x, int(bounds.W)) - int(bounds.X)
	dy := y - int(bounds.Y)
	at := struct{ X, Y, W, H int32 }{int32(dx), int32(dy), 4000, int32(size * 2)}
	pGdipAddPathStringI.Call(path, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)-1), fam, uintptr(style), f32(float64(size)),
		uintptr(unsafe.Pointer(&at)), 0)
	a, c := wPoint{int32(dx + int(bounds.X)), 0}, wPoint{int32(dx + int(bounds.X+bounds.W)), 0}
	var br uintptr
	pGdipCreateLineBrushI.Call(uintptr(unsafe.Pointer(&a)), uintptr(unsafe.Pointer(&c)), uintptr(kCyan), uintptr(kViolet), 0, uintptr(unsafe.Pointer(&br)))
	pGdipFillPath.Call(g, br, path)
	pGdipDeleteBrush.Call(br)
	return int(bounds.W)
}

// flag paints the flag of Kurdistan: red, white and green, the golden sun of 21 rays.
func (q *pnt) flag(x, y, w int) {
	h := w * 2 / 3
	x = q.mx(x, w)
	g := q.gfx()
	defer pGdipDeleteGraphics.Call(g)
	fill := func(c uint32, f func(br uintptr)) {
		var br uintptr
		pGdipCreateSolidFill.Call(uintptr(c), uintptr(unsafe.Pointer(&br)))
		f(br)
		pGdipDeleteBrush.Call(br)
	}
	band := h / 3
	fill(argb(255, 237, 32, 36), func(br uintptr) { pGdipFillRectangleI.Call(g, br, uintptr(x), uintptr(y), uintptr(w), uintptr(band)) })
	fill(kWhite, func(br uintptr) {
		pGdipFillRectangleI.Call(g, br, uintptr(x), uintptr(y+band), uintptr(w), uintptr(h-2*band))
	})
	fill(argb(255, 39, 142, 67), func(br uintptr) {
		pGdipFillRectangleI.Call(g, br, uintptr(x), uintptr(y+h-band), uintptr(w), uintptr(band))
	})
	cx, cy := float64(x)+float64(w)/2, float64(y)+float64(h)/2
	R, r := float64(w)*4.4/30, float64(w)*2.3/30
	pts := make([]wPoint, 42)
	for i := range pts {
		a := -1.5707963 + float64(i)*3.14159265/21
		rr := R
		if i%2 == 1 {
			rr = r
		}
		pts[i] = wPoint{int32(cx + rr*math.Cos(a)), int32(cy + rr*math.Sin(a))}
	}
	fill(argb(255, 254, 189, 17), func(br uintptr) {
		pGdipFillPolygonI.Call(g, br, uintptr(unsafe.Pointer(&pts[0])), uintptr(len(pts)), 0)
		d := int(float64(w) * 4.2 / 30)
		pGdipFillEllipseI.Call(g, br, uintptr(int(cx)-d/2), uintptr(int(cy)-d/2), uintptr(d), uintptr(d))
	})
}

// spot remembers something clickable drawn at x, y (frame pixels, before mirroring).
func (q *pnt) spot(x, y, w, h int, disabled bool, f func()) bool {
	r := q.rect(x, y, w, h)
	q.u.spots = append(q.u.spots, spot{r: r, onClick: f, disabled: disabled})
	i := len(q.u.spots) - 1
	return i == q.u.hover && !disabled
}

// Button kinds.
const (
	bNormal = iota
	bPrimary
	bDanger
)

// button draws a button whose width fits its label (w 0) and gives that width.
func (q *pnt) button(label string, x, y, w, h int, kind int, small, disabled bool, f func()) int {
	font := q.u.font("Segoe UI Semibold", 14, false)
	if small {
		font = q.u.font("Segoe UI Semibold", 13, false)
	}
	if w == 0 {
		tw, _ := q.measure(label, font, 2000, false)
		w = tw + q.u.px(32)
		if small {
			w = tw + q.u.px(24)
		}
	}
	hot := q.spot(x, y, w, h, disabled, f)
	r := q.u.px(11)
	if small {
		r = q.u.px(9)
	}
	tc := kText
	switch kind {
	case bPrimary:
		c1, c2 := kCyan, kViolet
		if hot {
			c1, c2 = argb(255, 60, 225, 255), argb(255, 170, 110, 255)
		}
		if disabled {
			c1, c2 = argb(110, 0, 212, 255), argb(110, 150, 80, 255)
		}
		q.box(x, y, w, h, r, c1, c2, false, 0)
		tc = kWhite
	case bDanger:
		q.box(x, y, w, h, r, kPanel2, kPanel2, false, argb(120, 255, 92, 108))
		tc = kRed
	default:
		border := kLine2
		if hot {
			border = argb(140, 0, 212, 255)
		}
		q.box(x, y, w, h, r, kPanel2, kPanel2, false, border)
	}
	if disabled {
		tc = kDim
	}
	q.text(label, x, y, w, h, font, tc, aCenter, false, false)
	return w
}

// pill draws a small rounded label (with a dot) and gives its width.
func (q *pnt) pill(label string, x, y int, c uint32, withDot bool) int {
	font := q.u.font("Segoe UI Semibold", 12, false)
	tw, _ := q.measure(label, font, 2000, false)
	pad := q.u.px(10)
	dotW := 0
	if withDot {
		dotW = q.u.px(13)
	}
	w, h := tw+2*pad+dotW, q.u.px(24)
	q.box(x, y, w, h, h/2, c&0x00FFFFFF|0x22000000, c&0x00FFFFFF|0x22000000, false, 0)
	if withDot {
		q.dot(x+pad+q.u.px(3), y+h/2, q.u.px(3), c)
	}
	q.text(label, x+pad+dotW, y, tw+q.u.px(2), h, font, c, aStart, false, false)
	return w
}

// card draws a card's frame; with a title, the title at its top.
func (q *pnt) card(x, y, w, h int, title string) {
	q.box(x, y, w, h, q.u.px(16), kPanel, kBg2, true, kLine)
	if title != "" {
		q.text(strings.ToUpper(title), x+q.u.px(18), y+q.u.px(16), w-q.u.px(36), q.u.px(18), q.u.font("Segoe UI Semibold", 12, false), kDim, aStart, false, false)
	}
}

// note draws a warning (amber) or information (cyan) box and gives its height.
func (q *pnt) note(s string, x, y, w int, info bool) int {
	font := q.u.font("Segoe UI", 14, false)
	pad := q.u.px(14)
	_, th := q.measure(s, font, w-2*pad, true)
	h := th + 2*q.u.px(12)
	if info {
		q.box(x, y, w, h, q.u.px(12), argb(14, 0, 212, 255), argb(14, 0, 212, 255), false, argb(64, 0, 212, 255))
		q.text(s, x+pad, y+q.u.px(12), w-2*pad, th, font, argb(255, 166, 236, 255), aStart, true, false)
	} else {
		q.box(x, y, w, h, q.u.px(12), argb(16, 255, 190, 70), argb(16, 255, 190, 70), false, argb(76, 255, 190, 70))
		q.text(s, x+pad, y+q.u.px(12), w-2*pad, th, font, argb(255, 255, 216, 138), aStart, true, false)
	}
	return h
}

// kv draws one key and value line of a card and gives its height.
func (q *pnt) kv(k, v string, x, y, w int, vc uint32) int {
	h := q.u.px(32)
	font := q.u.font("Segoe UI", 14, false)
	q.text(k, x, y, w/2, h, font, kMuted, aStart, false, false)
	q.text(v, x+w/2, y, w-w/2, h, font, vc, aEnd, false, false)
	q.line(x, y+h-1, w, argb(26, 120, 160, 255))
	return h
}

// ------------------------------------------------------------------ the frame

func (u *ui) paint() {
	var ps wPaint
	hdc, _, _ := pBeginPaint.Call(u.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer pEndPaint.Call(u.hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc wRect
	pGetClientRect.Call(u.hwnd, uintptr(unsafe.Pointer(&rc)))
	u.w, u.h = int(rc.R), int(rc.B)
	if u.w <= 0 || u.h <= 0 {
		return
	}
	mem, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBitmap.Call(hdc, uintptr(u.w), uintptr(u.h))
	old, _, _ := pSelectObject.Call(mem, bmp)
	u.frame(mem)
	pBitBlt.Call(hdc, 0, 0, uintptr(u.w), uintptr(u.h), mem, 0, 0, 0x00CC0020)
	pSelectObject.Call(mem, old)
	pDeleteObject.Call(bmp)
	pDeleteDC.Call(mem)
	if u.hover >= len(u.spots) {
		u.hover = -1
	}
}

// frame draws the whole window into mem (u.w by u.h).
func (u *ui) frame(mem uintptr) {
	q := &pnt{u: u, dc: mem, w: u.w, rtl: u.rtl()}
	u.spots = u.spots[:0]

	q.box(0, 0, u.w, u.h, 0, kBg, kBg, false, 0)
	q.glow(u.w-u.px(160), -u.px(60), u.px(520), argb(34, 150, 80, 255))
	q.glow(u.px(120), u.h+u.px(40), u.px(440), argb(24, 0, 212, 255))
	u.mu.Lock()
	s := u.snap
	u.mu.Unlock()
	u.drawSide(q)
	u.drawTop(q)
	// The page, scrolled, inside its area.
	side, top := u.px(236), u.px(68)
	cx, cy, cw, ch := side, top, u.w-side, u.h-top
	pSaveDC.Call(mem)
	cr := q.rect(cx, cy, cw, ch)
	pIntersectClipRect.Call(mem, uintptr(cr.L), uintptr(cr.T), uintptr(cr.R), uintptr(cr.B))
	pad := u.px(26)
	before := len(u.spots)
	var height int
	if s == nil {
		q.text("…", cx, cy+u.px(40), cw, u.px(40), u.font("Segoe UI", 20, false), kDim, aCenter, false, false)
	} else {
		height = u.drawPage(q, s, cx+pad, cy+u.px(24)-u.scroll, cw-2*pad)
	}
	pRestoreDC.Call(mem, ^uintptr(0))
	_ = mem
	// Spots scrolled out of the page's area cannot be clicked.
	for i := before; i < len(u.spots); i++ {
		r := &u.spots[i].r
		if r.B <= cr.T || r.T >= cr.B {
			u.spots[i].onClick = nil
			*r = wRect{}
		} else {
			r.T, r.B = max(r.T, cr.T), min(r.B, cr.B)
		}
	}
	u.maxScr = max(0, height+u.px(64)-ch)
	if u.scroll > u.maxScr {
		u.scroll = u.maxScr
		pPostMessageW.Call(u.hwnd, wmRefresh, 0, 0)
	}
	if u.maxScr > 0 {
		// A thin bar at the page's end edge: where in the page the view is.
		track := ch - u.px(24)
		thumb := max(u.px(40), track*ch/(ch+u.maxScr))
		ty := cy + u.px(12) + (track-thumb)*u.scroll/max(1, u.maxScr)
		q.box(u.w-u.px(10), ty, u.px(5), thumb, u.px(3), argb(70, 120, 160, 255), argb(70, 120, 160, 255), true, 0)
	}
	u.drawToasts(q)
}

func (u *ui) drawSide(q *pnt) {
	w := u.px(236)
	q.box(0, 0, w, u.h, 0, kSide, argb(255, 8, 13, 26), true, 0)
	q.box(w-u.px(1), 0, u.px(1), u.h, 0, kLine, kLine, false, 0)
	// Logo: the flag's colours in a small mark, then the name and version.
	q.box(u.px(22), u.px(22), u.px(34), u.px(34), u.px(9), kCyan, kViolet, false, 0)
	q.text("", u.px(22), u.px(22), u.px(34), u.px(34), u.font("Segoe MDL2 Assets", 16, false), kWhite, aCenter, false, true)
	q.gradText("ITZBINAR", u.px(66), u.px(20), u.px(20), true)
	q.text("v"+Version, u.px(66), u.px(44), u.px(140), u.px(16), u.font("Segoe UI", 11, false), kDim, aStart, false, true)
	y := u.px(78)
	for _, pg := range uiPages {
		pg := pg
		x, bw, bh := u.px(14), w-u.px(28), u.px(42)
		hot := q.spot(x, y, bw, bh, false, func() {
			u.page, u.scroll = pg.id, 0
			go u.gather(false)
			if pg.id == "logs" {
				u.loadLog()
			}
		})
		c := kMuted
		if pg.id == u.page {
			q.box(x, y, bw, bh, u.px(11), argb(42, 0, 212, 255), argb(42, 150, 80, 255), false, kLine2)
			c = kWhite
		} else if hot {
			q.box(x, y, bw, bh, u.px(11), argb(18, 120, 160, 255), argb(18, 120, 160, 255), false, 0)
			c = kText
		}
		q.text(pg.glyph, x+u.px(12), y, u.px(22), bh, u.font("Segoe MDL2 Assets", 15, false), c, aCenter, false, true)
		q.text(u.t(pg.id), x+u.px(44), y, bw-u.px(52), bh, u.font("Segoe UI", 14, false), c, aStart, false, false)
		y += bh + u.px(4)
	}
	q.line(u.px(22), u.h-u.px(52), w-u.px(44), kLine)
	q.flag(u.px(24), u.h-u.px(36), u.px(24))
	q.text(u.t("madeby"), u.px(56), u.h-u.px(42), w-u.px(70), u.px(28), u.font("Segoe UI", 12, false), kDim, aStart, false, false)
}

func (u *ui) drawTop(q *pnt) {
	side := u.px(236)
	h := u.px(68)
	q.line(side, h-1, u.w-side, kLine)
	q.text(u.t(u.page), side+u.px(26), 0, u.px(500), h, u.font("Segoe UI Semibold", 19, false), kText, aStart, false, false)
	// Languages, at the end of the bar.
	langs := []struct{ id, name string }{{"ckb", "کوردی"}, {"ar", "العربية"}, {"en", "English"}}
	font := u.font("Segoe UI", 13, false)
	bw, bh := u.px(78), u.px(30)
	total := bw*3 + u.px(6)
	x := u.w - u.px(26) - total
	y := (h - bh - u.px(6)) / 2
	q.box(x, y, total, bh+u.px(6), u.px(10), kPanel, kPanel, false, kLine)
	order := langs
	if q.rtl {
		order = []struct{ id, name string }{langs[2], langs[1], langs[0]}
	}
	for i, l := range order {
		l := l
		bx := x + u.px(3) + i*bw
		q.spot(bx, y+u.px(3), bw, bh, false, func() {
			u.lang = l.id
			u.dropFonts()
			u.act("setOption", map[string]any{"key": "language", "value": l.id}, "")
		})
		c := kMuted
		if l.id == u.lang {
			q.box(bx, y+u.px(3), bw, bh, u.px(8), kCyan, kViolet, false, 0)
			c = kWhite
		}
		q.text(l.name, bx, y+u.px(3), bw, bh, font, c, aCenter, false, false)
	}
}

func (u *ui) drawToasts(q *pnt) {
	now := time.Now()
	keep := u.toasts[:0]
	for _, t := range u.toasts {
		if now.Before(t.until) {
			keep = append(keep, t)
		}
	}
	u.toasts = keep
	y := u.h - u.px(22)
	font := u.font("Segoe UI", 14, false)
	for i := len(u.toasts) - 1; i >= 0; i-- {
		t := u.toasts[i]
		w := u.px(420)
		_, th := q.measure(t.text, font, w-u.px(32), true)
		h := th + u.px(24)
		y -= h
		border := argb(128, 62, 224, 143)
		if t.bad {
			border = argb(128, 255, 92, 108)
		}
		x := u.w - u.px(22) - w
		q.box(x, y, w, h, u.px(12), kPanel2, kPanel2, false, border)
		q.text(t.text, x+u.px(16), y+u.px(12), w-u.px(32), th, font, kText, aStart, true, false)
		y -= u.px(8)
	}
	if len(u.toasts) > 0 {
		time.AfterFunc(500*time.Millisecond, func() { pPostMessageW.Call(u.hwnd, wmRefresh, 0, 0) })
	}
}

// ------------------------------------------------------------------ the pages

func (u *ui) drawPage(q *pnt, s *uiSnap, x, y, w int) int {
	switch u.page {
	case "settings":
		return u.pageSettings(q, s, x, y, w)
	case "sessions":
		return u.pageSessions(q, s, x, y, w)
	case "cache":
		return u.pageCache(q, s, x, y, w)
	case "layer":
		return u.pageLayer(q, s, x, y, w)
	case "mods":
		return u.pageMods(q, s, x, y, w)
	case "tools":
		return u.pageTools(q, s, x, y, w)
	case "logs":
		return u.pageLogs(q, s, x, y, w)
	case "about":
		return u.pageAbout(q, s, x, y, w)
	}
	return u.pageHome(q, s, x, y, w)
}

func numFmt(n int) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func (u *ui) homeNotes(s *uiSnap) []struct {
	text string
	info bool
} {
	var n []struct {
		text string
		info bool
	}
	add := func(t string, info bool) {
		n = append(n, struct {
			text string
			info bool
		}{t, info})
	}
	o := s.Opt
	low := s.Heap > 0 && s.Heap < 1024
	ceiling := s.St.EvictCeilingNow()
	if low {
		add(u.t("guard"), false)
	}
	if s.Fore && o.Foresight != "off" && ((s.Evict && o.Evict != "off" && (low || o.Evict != "auto")) || s.Heap >= 1024) {
		add(u.t("fsOn"), true)
	}
	if s.Hot && s.Evict && o.Evict != "off" && o.HotStart != "off" && (low || (o.HotStart != "auto" && o.Evict != "auto")) {
		n := o.HotStart
		if n == "auto" {
			n = fmt.Sprint(EvictNumber(o.Evict, ceiling) / 2)
		}
		add(u.t("hotOn", "n", n), true)
	}
	if s.Evict && low && o.Evict != "off" {
		if s.Smart && (o.Evict == "auto" || o.Evict == "smart") {
			add(u.t("evictSmart", "n", ceiling), true)
		} else {
			add(u.t("evictOn", "n", EvictNumber(o.Evict, ceiling)), true)
		}
	}
	if s.St.HeapLostMin > 0 && low {
		add(u.t("heapTip", "n", s.St.HeapLostMin, "m", max(5, s.St.HeapLostMin-5)), false)
	}
	return n
}

func (u *ui) pageHome(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	// The hero.
	heroH := px(290)
	if s.Run != nil {
		heroH = px(300)
	}
	q.box(x, y, w, heroH, px(22), argb(255, 14, 26, 48), argb(255, 24, 18, 52), false, kLine2)
	q.flag(x+w-px(28)-px(54), y+px(26), px(54))
	iy := y + px(28)
	ix := x + px(28)
	status, sc := u.t("ready"), kGreen
	if s.Run != nil {
		status, sc = u.t("running"), kCyan
	} else if s.Game == "" {
		status, sc = u.t("nogame"), kAmber
	}
	pw := q.pill(status, ix, iy, sc, true)
	q.pill("v"+s.Version, ix+pw+px(8), iy, kMuted, false)
	q.gradText("ITZBINAR", ix, iy+px(38), px(44), true)
	q.text(u.t("tagline"), ix, iy+px(98), w-px(56), px(22), u.font("Segoe UI", 14, false), kMuted, aStart, false, false)
	by := iy + px(134)
	switch {
	case s.Run != nil:
		r := s.Run
		el := "00:00:00"
		if !r.Start.IsZero() {
			d := time.Since(r.Start)
			el = fmt.Sprintf("%02d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
		}
		q.text(u.t("time"), ix, by-px(4), px(200), px(18), u.font("Segoe UI", 12, false), kDim, aStart, false, false)
		q.text(el, ix, by+px(12), px(220), px(44), u.font("Segoe UI Semibold", 32, false), kText, aStart, false, true)
		phase, pc := u.t("loading"), kCyan
		if r.Phase == "ingame" {
			phase, pc = u.t("ingame"), kGreen
		}
		q.pill(phase, ix+px(250), by, pc, true)
		q.text(fmt.Sprintf("%s: %s %s  (+%s)", u.t("shaderCache"), numFmt(r.Files), u.t("files"), numFmt(max(0, r.Files-r.Before.Files))),
			ix+px(250), by+px(32), w-px(600), px(24), u.font("Segoe UI", 14, false), kMuted, aStart, false, false)
		q.button(u.t("stop"), x+w-px(28)-px(150), by+px(10), px(150), px(42), bDanger, false, false, func() {
			if u.confirm(u.t("stop"), u.t("stopQ")) {
				u.act("stop", nil, "")
			}
		})
		by += px(24)
	case s.Game == "":
		bw := q.button(u.t("choose"), ix, by, 0, px(52), bPrimary, false, false, func() { u.act("pickGame", nil, "") })
		q.button(u.t("find"), ix+bw+px(10), by+px(5), 0, px(42), bNormal, false, false, func() { u.act("findGame", nil, "") })
	default:
		bw := q.button("▶  "+u.t("play"), ix, by, px(180), px(52), bPrimary, false, false, func() { u.act("play", map[string]any{"console": "auto"}, "") })
		bx := ix + bw + px(10)
		bx += q.button(u.t("playX"), bx, by+px(5), 0, px(42), bNormal, false, false, func() { u.act("play", map[string]any{"console": "series-x"}, "") }) + px(10)
		q.button(u.t("playS"), bx, by+px(5), 0, px(42), bNormal, false, false, func() { u.act("play", map[string]any{"console": "series-s"}, "") })
	}
	// Chips.
	cy := y + heroH - px(48)
	chip := func(cx int, k, v string) int {
		f := u.font("Segoe UI", 13, false)
		kw, _ := q.measure(k+": ", f, 1000, false)
		vw, _ := q.measure(v, u.font("Segoe UI Semibold", 13, false), 1000, false)
		cw := kw + vw + px(24)
		q.box(cx, cy, cw, px(30), px(9), argb(128, 6, 10, 19), argb(128, 6, 10, 19), false, kLine)
		q.text(k+": ", cx+px(12), cy, kw, px(30), f, kMuted, aStart, false, false)
		q.text(v, cx+px(12)+kw, cy, vw+px(2), px(30), u.font("Segoe UI Semibold", 13, false), kText, aStart, false, true)
		return cw + px(8)
	}
	cx := ix
	cx += chip(cx, u.t("rec"), consoleName(s.Prof.Console))
	cx += chip(cx, u.t("fps"), s.Prof.FrameRate+" fps")
	chip(cx, u.t("tier"), s.Prof.Tier)
	y += heroH + px(16)

	for _, n := range u.homeNotes(s) {
		y += q.note(n.text, x, y, w, n.info) + px(10)
	}
	y += px(6)

	// Three cards: graphics, processor, last session.
	gap := px(16)
	cw := (w - 2*gap) / 3
	ch := px(236)
	pad := px(18)
	q.card(x, y, cw, ch, u.t("gpu"))
	q.text(s.HW.GPU, x+pad, y+px(42), cw-2*pad, px(26), u.font("Segoe UI Semibold", 16, false), kText, aStart, false, true)
	ky := y + px(74)
	ky += q.kv("VRAM", fmt.Sprintf("%d GB", s.HW.VramGB()), x+pad, ky, cw-2*pad, kText)
	ky += q.kv(u.t("driver"), orDash(s.HW.Driver), x+pad, ky, cw-2*pad, kText)
	ky += px(10)
	switch {
	case s.Heap == 0:
		q.pill(u.t("heapNa"), x+pad, ky, kMuted, false)
	case s.Heap >= 1024:
		q.pill(u.t("heapUp", "n", s.Heap), x+pad, ky, kGreen, true)
	default:
		q.pill(u.t("heapDef"), x+pad, ky, kAmber, true)
		q.button(u.t("heapFix"), x+pad, ky+px(32), 0, px(32), bNormal, true, false, func() { u.page = "tools"; u.act("nvfix", nil, "") })
	}
	x2 := x + cw + gap
	q.card(x2, y, cw, ch, u.t("cpu"))
	q.text(orDash(strings.TrimSpace(s.HW.CPU)), x2+pad, y+px(42), cw-2*pad, px(26), u.font("Segoe UI Semibold", 16, false), kText, aStart, false, true)
	ky = y + px(74)
	ky += q.kv(u.t("threads"), fmt.Sprint(s.HW.Threads), x2+pad, ky, cw-2*pad, kText)
	ky += q.kv(u.t("ram"), fmt.Sprintf("%d GB", s.HW.RAMGB), x2+pad, ky, cw-2*pad, kText)
	tc := kRed
	if s.Prof.Tier == "HIGH" {
		tc = kGreen
	} else if s.Prof.Tier == "MEDIUM" {
		tc = kAmber
	}
	q.kv(u.t("tier"), s.Prof.Tier, x2+pad, ky, cw-2*pad, tc)
	x3 := x2 + cw + gap
	q.card(x3, y, cw, ch, u.t("last"))
	last := s.Last
	if last == nil && len(s.Sessions) > 0 {
		last = &s.Sessions[len(s.Sessions)-1]
	}
	if last != nil {
		ky = y + px(46)
		ky += q.kv(u.t("played"), fmt.Sprintf("%d %s", last.Minutes, u.t("min")), x3+pad, ky, cw-2*pad, kText)
		if last.DeviceLost {
			ky += q.kv(u.t("health"), u.t("lost"), x3+pad, ky, cw-2*pad, kRed)
		} else {
			ky += q.kv(u.t("health"), u.t("clean"), x3+pad, ky, cw-2*pad, kGreen)
		}
		ky += q.kv(u.t("newFiles"), "+"+numFmt(last.Added), x3+pad, ky, cw-2*pad, kText)
		q.text(last.CodeText, x3+pad, ky+px(6), cw-2*pad, px(60), u.font("Segoe UI", 12, false), kDim, aStart, true, true)
	} else {
		q.text(u.t("nosess"), x3+pad, y+px(60), cw-2*pad, px(80), u.font("Segoe UI", 14, false), kDim, aCenter, true, false)
	}
	y += ch + gap
	// Cache and game folder.
	cw2 := (w - gap) / 2
	ch2 := px(150)
	q.card(x, y, cw2, ch2, u.t("shaderCache"))
	q.text(fmt.Sprintf("%s  %s · %s MB", numFmt(s.Cache.Files), u.t("files"), numFmt(s.Cache.MB)), x+pad, y+px(44), cw2-2*pad, px(32),
		u.font("Segoe UI Semibold", 20, false), kText, aStart, false, false)
	q.kv(u.t("free"), numFmt(int(s.FreeMB))+" MB", x+pad, y+px(90), cw2-2*pad, kText)
	xg := x + cw2 + gap
	q.card(xg, y, cw2, ch2, u.t("gameFolder"))
	q.text(orDash(s.Game), xg+pad, y+px(42), cw2-2*pad, px(44), u.font("Segoe UI", 13, false), kMuted, aStart, true, true)
	q.button(u.t("change"), xg+pad, y+px(98), 0, px(34), bNormal, true, false, func() { u.act("pickGame", nil, "") })
	y += ch2
	return y - y0
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// uiOptions: the settings rows (options.ini key, Options field, description key, choices).
var uiOptions = []struct {
	key, field, desc string
	vals             [][2]string
}{
	{"game_settings", "GameSettings", "s_gs", [][2]string{{"auto", "auto"}, {"quality", "quality"}, {"fps", "fps"}, {"off", "off"}}},
	{"display", "Display", "s_disp", [][2]string{{"auto", "auto"}, {"fullscreen", "fullscreen"}, {"window", "window"}}},
	{"pad_keys", "PadKeys", "s_padkeys", [][2]string{{"auto", "auto"}, {"off", "off"}}},
	{"console", "Console", "s_console", [][2]string{{"auto", "auto"}, {"series-x", "Xbox Series X"}, {"series-s", "Xbox Series S"}}},
	{"frame_rate", "FrameRate", "s_fps", [][2]string{{"auto", "auto"}, {"30", "30 fps"}, {"40", "40 fps"}, {"60", "60 fps"}}},
	{"stream_budget", "StreamBudget", "s_budget", [][2]string{{"auto", "auto"}, {"default", "def"}, {"2000", "2000 MB"}, {"2500", "2500 MB"}, {"3000", "3000 MB"}, {"4000", "4000 MB"}, {"5000", "5000 MB"}}},
	{"keep_drawn", "KeepDrawn", "s_keep", [][2]string{{"auto", "auto"}, {"on", "on"}, {"off", "off"}}},
	{"evict_pipelines", "Evict", "s_evict", [][2]string{{"auto", "auto"}, {"smart", "smart"}, {"off", "off"}, {"6000", "6000"}, {"9000", "9000"}, {"12000", "12000"}, {"15000", "15000"}, {"20000", "20000"}}},
	{"foresight", "Foresight", "s_fs", [][2]string{{"auto", "auto"}, {"off", "off"}}},
	{"hot_start", "HotStart", "s_hot", [][2]string{{"auto", "auto"}, {"off", "off"}, {"3000", "3000"}, {"6000", "6000"}, {"8000", "8000"}}},
	{"overlay_theme", "OverlayTheme", "s_theme", [][2]string{{"itzbinar", "ITZBINAR"}, {"midnight", "midnight"}, {"stealth", "stealth"}, {"petrol", "petrol"}, {"wine", "wine"}, {"off", "off"}}},
	{"perf_overlay", "PerfOverlay", "s_perf", [][2]string{{"auto", "auto"}, {"off", "off"}, {"mini", "mini"}, {"medium", "medium"}}},
	{"intro", "Intro", "s_intro", [][2]string{{"off", "off"}, {"on", "on"}}},
	{"text_probe", "TextProbe", "s_probe", [][2]string{{"off", "off"}, {"on", "on"}}},
	{"analysis", "Analysis", "s_anal", [][2]string{{"off", "off"}, {"on", "on"}}},
	{"play_threads", "PlayThreads", "s_play", [][2]string{{"auto", "auto"}, {"low", "low"}, {"medium", "medium"}, {"high", "high"}, {"max", "max"}}},
	{"preload_threads", "PreloadThreads", "s_threads", [][2]string{{"auto", "auto"}, {"4", "4"}, {"8", "8"}, {"12", "12"}, {"16", "16"}}},
	{"language", "Language", "s_lang", [][2]string{{"auto", "auto"}, {"ckb", "کوردی"}, {"ar", "العربية"}, {"en", "English"}}},
}

func (u *ui) choiceLabel(l string) string {
	if _, ok := uiText["en"][l]; ok {
		return u.t(l)
	}
	return l
}

func (u *ui) pageSettings(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	if s.OptErr != "" {
		y += q.note(s.OptErr, x, y, w, false) + px(12)
	}
	y += q.note(u.t("apply"), x, y, w, true) + px(16)
	// Rows inside one card.
	pad := px(20)
	selW := px(230)
	type row struct{ h int }
	tf := u.font("Segoe UI Semibold", 14, false)
	df := u.font("Segoe UI", 13, false)
	var heights []int
	for _, o := range uiOptions {
		_, th := q.measure(u.t("o_"+o.desc[2:]), tf, w-2*pad-selW-px(18), true)
		_, dh := q.measure(u.t(o.desc), df, w-2*pad-selW-px(18), true)
		heights = append(heights, max(th+dh+px(30), px(64)))
	}
	total := 0
	for _, h := range heights {
		total += h
	}
	q.card(x, y, w, total+px(8), "")
	ry := y + px(4)
	for i, o := range uiOptions {
		o := o
		h := heights[i]
		lw := w - 2*pad - selW - px(18)
		_, th := q.measure(u.t("o_"+o.desc[2:]), tf, lw, true)
		q.text(u.t("o_"+o.desc[2:]), x+pad, ry+px(14), lw, th, tf, kText, aStart, true, false)
		q.text(u.t(o.desc), x+pad, ry+px(16)+th, lw, h-th-px(20), df, kMuted, aStart, true, false)
		cur := optionValue(s.Opt, o.field)
		vals := o.vals
		found := false
		for _, v := range vals {
			if v[0] == cur {
				found = true
			}
		}
		if !found && cur != "" {
			vals = append(append([][2]string{}, vals...), [2]string{cur, cur})
		}
		label := cur
		curI := -1
		for i, v := range vals {
			if v[0] == cur {
				label, curI = u.choiceLabel(v[1]), i
			}
		}
		sx, sy, sh := x+w-pad-selW, ry+(h-px(40))/2, px(40)
		hot := q.spot(sx, sy, selW, sh, false, func() {
			labels := make([]string, len(vals))
			for i, v := range vals {
				labels[i] = u.choiceLabel(v[1])
			}
			if pick := u.choose(labels, curI); pick >= 0 && vals[pick][0] != cur {
				u.act("setOption", map[string]any{"key": o.key, "value": vals[pick][0]}, u.t("saved"))
				if o.key == "language" {
					if vals[pick][0] == "auto" {
						u.lang = u.pickLangAuto()
					} else {
						u.lang = vals[pick][0]
					}
					u.dropFonts()
				}
			}
		})
		border := kLine2
		if hot {
			border = argb(150, 0, 212, 255)
		}
		q.box(sx, sy, selW, sh, px(10), kPanel2, kPanel2, false, border)
		q.text(label, sx+px(14), sy, selW-px(44), sh, u.font("Segoe UI", 14, false), kText, aStart, false, false)
		q.text("", sx+selW-px(34), sy, px(22), sh, u.font("Segoe MDL2 Assets", 10, false), kMuted, aCenter, false, true)
		if i < len(uiOptions)-1 {
			q.line(x+pad, ry+h-1, w-2*pad, kLine)
		}
		ry += h
	}
	y += total + px(8) + px(16)
	// Learned from crashes.
	L := s.St
	learned := u.t("none")
	if L.BudgetCut > 0 || L.HeapLostMin > 0 {
		learned = u.t("learnedTxt", "c", L.BudgetCut, "h", L.HeapLostMin)
	}
	_, lh := q.measure(learned, df, w-2*pad, true)
	ch := px(50) + lh + px(60)
	q.card(x, y, w, ch, u.t("learned"))
	q.text(learned, x+pad, y+px(44), w-2*pad, lh, df, kMuted, aStart, true, false)
	q.button(u.t("reset"), x+pad, y+px(54)+lh, 0, px(34), bNormal, true, false, func() { u.act("resetLearned", nil, u.t("done")) })
	y += ch
	return y - y0
}

func (u *ui) pickLangAuto() string { return localeLang() }

// optionValue is an Options field by name, as text.
func optionValue(o Options, field string) string {
	v := map[string]string{
		"Console": o.Console, "FrameRate": o.FrameRate, "StreamBudget": o.StreamBudget, "KeepDrawn": o.KeepDrawn,
		"Evict": o.Evict, "OverlayTheme": o.OverlayTheme, "PerfOverlay": o.PerfOverlay, "Intro": o.Intro,
		"GameSettings": o.GameSettings, "Foresight": o.Foresight, "TextProbe": o.TextProbe, "HotStart": o.HotStart,
		"Analysis": o.Analysis, "PlayThreads": o.PlayThreads, "PreloadThreads": o.PreloadThreads, "Language": o.Language,
		"Display": o.Display, "PadKeys": o.PadKeys,
	}
	return v[field]
}

func (u *ui) pageSessions(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	ss := s.Sessions
	if len(ss) == 0 {
		q.card(x, y, w, px(120), "")
		q.text(u.t("nosess"), x, y, w, px(120), u.font("Segoe UI", 14, false), kDim, aCenter, false, false)
		return px(120)
	}
	mins, crashes, longest := 0, 0, 0
	for _, e := range ss {
		mins += e.Minutes
		if e.DeviceLost {
			crashes++
		} else {
			longest = max(longest, e.Minutes)
		}
	}
	gap := px(16)
	sw := (w - 3*gap) / 4
	stat := func(i int, k, v string) {
		sx := x + i*(sw+gap)
		q.card(sx, y, sw, px(100), u.t(k))
		q.text(v, sx+px(18), y+px(42), sw-px(36), px(40), u.font("Segoe UI Semibold", 24, false), kText, aStart, false, true)
	}
	stat(0, "total", fmt.Sprint(len(ss)))
	stat(1, "hours", fmt.Sprintf("%.1f", float64(mins)/60))
	stat(2, "crashes", fmt.Sprint(crashes))
	stat(3, "longest", fmt.Sprintf("%d %s", longest, u.t("min")))
	y += px(100) + gap
	// The chart: one bar per session, red where the GPU was lost.
	chH := px(240)
	q.card(x, y, w, chH, "")
	mx := 30
	for _, e := range ss {
		mx = max(mx, e.Minutes)
	}
	pad := px(28)
	area := w - 2*pad
	bw := max(px(4), area/len(ss)-px(4))
	q.text(fmt.Sprintf("%d %s", mx, u.t("min")), x+pad, y+px(10), px(200), px(20), u.font("Segoe UI", 12, false), kDim, aStart, false, true)
	base := y + chH - pad
	q.line(x+pad, base, area, kLine2)
	for i, e := range ss {
		h := max(px(3), (chH-2*pad-px(20))*e.Minutes/mx)
		bx := x + pad + i*area/len(ss)
		if e.DeviceLost {
			q.box(bx, base-h, bw, h, px(3), kRed, kRed, true, 0)
		} else {
			q.box(bx, base-h, bw, h, px(3), kViolet, kCyan, true, 0)
		}
	}
	y += chH + gap
	// The last 20.
	rows := ss
	if len(rows) > 20 {
		rows = rows[len(rows)-20:]
	}
	rh := px(40)
	th := px(44) + rh*len(rows) + px(12)
	q.card(x, y, w, th, "")
	cols := []int{0, w * 32 / 100, w * 48 / 100, w * 66 / 100, w * 86 / 100}
	hf, bf := u.font("Segoe UI Semibold", 12, false), u.font("Segoe UI", 13, false)
	heads := []string{u.t("date"), u.t("played"), u.t("console"), u.t("health"), u.t("newFiles")}
	for i, hd := range heads {
		q.text(hd, x+pad+cols[i], y+px(10), px(200), px(28), hf, kDim, aStart, false, false)
	}
	ry := y + px(44)
	for i := len(rows) - 1; i >= 0; i-- {
		e := rows[i]
		q.line(x+pad, ry, w-2*pad, kLine)
		q.text(e.Start.Format("02/01/2006 15:04"), x+pad+cols[0], ry, cols[1]-px(10), rh, bf, kText, aStart, false, true)
		q.text(fmt.Sprintf("%d %s", e.Minutes, u.t("min")), x+pad+cols[1], ry, cols[2]-cols[1], rh, bf, kText, aStart, false, false)
		q.text(consoleName(e.Console), x+pad+cols[2], ry, cols[3]-cols[2], rh, bf, kText, aStart, false, true)
		if e.DeviceLost {
			q.pill(u.t("lost"), x+pad+cols[3], ry+px(8), kRed, true)
		} else {
			q.pill(u.t("clean"), x+pad+cols[3], ry+px(8), kGreen, true)
		}
		q.text("+"+numFmt(e.Added), x+pad+cols[4], ry, w-2*pad-cols[4], rh, bf, kText, aStart, false, true)
		ry += rh
	}
	y += th
	return y - y0
}

// opBox shows a tool's progress or result under its button; its height.
func (u *ui) opBox(q *pnt, s *uiSnap, name string, x, y, w int) int {
	op := s.Op
	if op == nil || op.Name != name {
		return 0
	}
	px := u.px
	if op.Running {
		txt := u.t("working")
		if op.Total > 0 {
			txt += fmt.Sprintf("  %s / %s", numFmt(int(op.Done)), numFmt(int(op.Total)))
		}
		q.text(txt, x, y+px(10), w, px(22), u.font("Segoe UI", 13, false), kMuted, aStart, false, false)
		if op.Total > 0 {
			q.box(x, y+px(38), w, px(8), px(4), argb(30, 120, 160, 255), argb(30, 120, 160, 255), false, 0)
			q.box(x, y+px(38), max(px(8), int(int64(w)*op.Done/op.Total)), px(8), px(4), kCyan, kViolet, false, 0)
			return px(54)
		}
		return px(36)
	}
	h := px(10)
	if op.Err != "" {
		h += q.note(op.Err, x, y+h, w, false)
	} else {
		h += q.note(u.t("done"), x, y+h, w, true)
	}
	if op.Result != "" && name != "backup" && name != "restore" {
		lines := strings.Split(strings.TrimSpace(op.Result), "\n")
		if len(lines) > 14 {
			lines = lines[len(lines)-14:]
		}
		lh := px(18)
		bh := len(lines)*lh + px(20)
		q.box(x, y+h+px(10), w, bh, px(12), argb(255, 5, 8, 16), argb(255, 5, 8, 16), false, kLine)
		f := u.font("Consolas", 12, false)
		for i, l := range lines {
			q.text(l, x+px(12), y+h+px(20)+i*lh, w-px(24), lh, f, argb(255, 185, 198, 226), aStart, false, true)
		}
		h += bh + px(10)
	}
	return h
}

func (u *ui) busy(s *uiSnap) bool { return s.Op != nil && s.Op.Running }

func (u *ui) pageCache(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	y += q.note(u.t("bkNote"), x, y, w, true) + px(16)
	gap := px(16)
	cw := (w - gap) / 2
	pad := px(18)
	// Left: the cache and Back up now.
	lh := px(190) + u.opHeight(s, "backup")
	q.card(x, y, cw, lh, u.t("shaderCache"))
	q.text(fmt.Sprintf("%s  %s · %s MB", numFmt(s.Cache.Files), u.t("files"), numFmt(s.Cache.MB)), x+pad, y+px(44), cw-2*pad, px(32),
		u.font("Segoe UI Semibold", 20, false), kText, aStart, false, false)
	q.kv(u.t("free"), numFmt(int(s.FreeMB))+" MB", x+pad, y+px(86), cw-2*pad, kText)
	dis := u.busy(s) || s.Run != nil
	bw := q.button(u.t("backupNow"), x+pad, y+px(132), 0, px(42), bPrimary, false, dis, func() { u.act("backup", nil, "") })
	q.button(u.t("openF"), x+pad+bw+px(10), y+px(136), 0, px(34), bNormal, true, false, func() { u.act("open", map[string]any{"what": "cache"}, "") })
	u.opBox(q, s, "backup", x+pad, y+px(176), cw-2*pad)
	// Right: the backups.
	x2 := x + cw + gap
	rows := max(1, len(s.Backups))
	rh := px(56)
	rhgt := px(46) + rows*rh + px(64) + u.opHeight(s, "restore")
	q.card(x2, y, cw, rhgt, u.t("backups"))
	ry := y + px(44)
	if len(s.Backups) == 0 {
		q.text(u.t("nobk"), x2+pad, ry, cw-2*pad, rh, u.font("Segoe UI", 14, false), kDim, aCenter, false, false)
		ry += rh
	}
	for _, b := range s.Backups {
		b := b
		q.text(strings.TrimPrefix(b.Name, "backup-"), x2+pad, ry+px(4), cw-2*pad-px(120), px(22), u.font("Segoe UI", 14, false), kText, aStart, false, true)
		q.text(fmt.Sprintf("%s %s · %s MB", numFmt(b.Files), u.t("files"), numFmt(b.MB)), x2+pad, ry+px(26), cw-2*pad-px(120), px(20),
			u.font("Segoe UI", 12, false), kDim, aStart, false, false)
		q.button(u.t("restore"), x2+cw-pad-px(110), ry+px(10), px(110), px(34), bNormal, true, dis, func() {
			if u.confirm(u.t("restore"), u.t("restoreQ")) {
				u.act("restore", map[string]any{"name": b.Name}, "")
			}
		})
		q.line(x2+pad, ry+rh-1, cw-2*pad, kLine)
		ry += rh
	}
	ry += u.opBox(q, s, "restore", x2+pad, ry, cw-2*pad)
	q.button(u.t("openF"), x2+pad, ry+px(14), 0, px(34), bNormal, true, false, func() { u.act("open", map[string]any{"what": "backups"}, "") })
	y += max(lh, rhgt)
	return y - y0
}

// opHeight is how tall a tool's progress or result is drawn.
func (u *ui) opHeight(s *uiSnap, name string) int {
	op := s.Op
	if op == nil || op.Name != name {
		return 0
	}
	if op.Running {
		return u.px(56)
	}
	h := u.px(64)
	if op.Result != "" && name != "backup" && name != "restore" {
		n := min(14, len(strings.Split(strings.TrimSpace(op.Result), "\n")))
		h += n*u.px(18) + u.px(30)
	}
	return h
}

func (u *ui) pageLayer(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	y += q.note(u.t("layerNote"), x, y, w, true) + px(16)
	rh := px(62)
	h := px(44) + rh*len(s.Layers) + px(64)
	q.card(x, y, w, h, "")
	pad := px(22)
	cols := []int{0, w * 36 / 100, w * 56 / 100, w * 66 / 100}
	hf := u.font("Segoe UI Semibold", 12, false)
	q.text("MB", x+pad+cols[2], y+px(12), px(80), px(26), hf, kDim, aStart, false, true)
	q.text(u.t("lru"), x+pad+cols[3], y+px(12), px(200), px(26), hf, kDim, aStart, false, false)
	ry := y + px(44)
	for _, l := range s.Layers {
		l := l
		q.line(x+pad, ry, w-2*pad, kLine)
		q.text(l.File, x+pad, ry+px(8), cols[1]-px(10), px(24), u.font("Segoe UI Semibold", 14, false), kText, aStart, false, true)
		q.text(l.Modified.Format("02/01/2006"), x+pad, ry+px(32), cols[1]-px(10), px(20), u.font("Segoe UI", 12, false), kDim, aStart, false, true)
		if l.Kind == "itzbinar" {
			q.pill(u.t("itzExe"), x+pad+cols[1], ry+px(19), kCyan, false)
		} else {
			q.pill(u.t("origExe"), x+pad+cols[1], ry+px(19), kMuted, false)
		}
		q.text(fmt.Sprintf("%.1f", l.MB), x+pad+cols[2], ry, px(80), rh, u.font("Segoe UI", 14, false), kText, aStart, false, true)
		yes := u.t("no")
		if l.Kind == "itzbinar" {
			yes = u.t("yes")
		}
		q.text(yes, x+pad+cols[3], ry, px(120), rh, u.font("Segoe UI", 14, false), kText, aStart, false, false)
		if l.Active {
			aw := u.px(90)
			q.pill(u.t("active"), x+w-pad-aw, ry+px(19), kGreen, true)
		} else {
			q.button(u.t("use"), x+w-pad-px(110), ry+px(14), px(110), px(34), bNormal, true, s.Run != nil, func() {
				u.act("activateLarp", map[string]any{"file": l.File}, u.t("done"))
			})
		}
		ry += rh
	}
	q.button(u.t("openF"), x+pad, ry+px(16), 0, px(34), bNormal, true, false, func() { u.act("open", map[string]any{"what": "bin"}, "") })
	y += h
	return y - y0
}

func (u *ui) pageMods(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	y += q.note(u.t("modsNote"), x, y, w, true) + px(16)
	rh := px(52)
	rows := max(1, len(s.Mods))
	h := px(16) + rh*rows + px(64)
	q.card(x, y, w, h, "")
	pad := px(22)
	ry := y + px(16)
	if len(s.Mods) == 0 {
		q.text(u.t("nomods"), x, ry, w, rh, u.font("Segoe UI", 14, false), kDim, aCenter, false, false)
		ry += rh
	}
	for _, m := range s.Mods {
		m := m
		q.text(fmt.Sprintf("%s   %.0f KB", m.Name, m.KB), x+pad, ry, w-2*pad-px(70), rh, u.font("Segoe UI", 14, false), kText, aStart, false, true)
		// The switch.
		sx, sy, sw, sh := x+w-pad-px(46), ry+(rh-px(24))/2, px(46), px(24)
		q.spot(sx, sy, sw, sh, s.Run != nil, func() { u.act("mod", map[string]any{"name": m.Name, "on": !m.Enabled}, "") })
		if m.Enabled {
			q.box(sx, sy, sw, sh, sh/2, kCyan, kViolet, false, 0)
			q.dot(sx+sw-sh/2, sy+sh/2, px(9), kWhite)
		} else {
			q.box(sx, sy, sw, sh, sh/2, argb(46, 120, 160, 255), argb(46, 120, 160, 255), false, 0)
			q.dot(sx+sh/2, sy+sh/2, px(9), kWhite)
		}
		q.line(x+pad, ry+rh-1, w-2*pad, kLine)
		ry += rh
	}
	q.button(u.t("openF"), x+pad, ry+px(16), 0, px(34), bNormal, true, false, func() { u.act("open", map[string]any{"what": "mods"}, "") })
	y += h
	return y - y0
}

func (u *ui) pageTools(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	gap := px(16)
	cw := (w - 2*gap) / 3
	pad := px(18)
	tools := []struct{ id, title, txt, btn string }{
		{"nvfix", "nv", "nvTxt", u.t("heapFix")}, {"scan", "scan", "scanTxt", u.t("run")}, {"zipLogs", "zip", "zipTxt", u.t("run")},
	}
	ch := px(200)
	for _, t := range tools {
		ch = max(ch, px(200)+u.opHeight(s, t.id))
	}
	for i, t := range tools {
		t := t
		tx := x + i*(cw+gap)
		q.card(tx, y, cw, ch, u.t(t.title))
		df := u.font("Segoe UI", 13, false)
		_, th := q.measure(u.t(t.txt), df, cw-2*pad, true)
		q.text(u.t(t.txt), tx+pad, y+px(44), cw-2*pad, th, df, kMuted, aStart, true, false)
		kind := bNormal
		if t.id == "nvfix" {
			kind = bPrimary
		}
		by := y + px(54) + th
		q.button(t.btn, tx+pad, by, 0, px(40), kind, false, u.busy(s), func() { u.act(t.id, nil, "") })
		u.opBox(q, s, t.id, tx+pad, by+px(44), cw-2*pad)
	}
	y += ch + gap
	q.card(x, y, w, px(72), "")
	bx := x + px(18)
	for _, f := range []struct{ id, label string }{{"root", "ITZBINAR"}, {"logs", "logs"}, {"cache", "cache"}, {"mods", "mods"}, {"backups", "backups"}} {
		f := f
		bx += q.button(f.label, bx, y+px(18), 0, px(36), bNormal, true, false, func() { u.act("open", map[string]any{"what": f.id}, "") }) + px(10)
	}
	y += px(72)
	return y - y0
}

func (u *ui) loadLog() {
	go func() {
		lines := TailLines(filepath.Join(u.g.p.logs, "play.log"), 400)
		u.mu.Lock()
		u.logL = lines
		u.mu.Unlock()
		pPostMessageW.Call(u.hwnd, wmRefresh, 0, 0)
	}()
	u.scroll = 1 << 30 // to the end once drawn
}

func (u *ui) pageLogs(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	bw := q.button(u.t("refresh"), x, y, 0, px(34), bNormal, true, false, u.loadLog)
	q.button(u.t("openF"), x+bw+px(10), y, 0, px(34), bNormal, true, false, func() { u.act("open", map[string]any{"what": "logs"}, "") })
	y += px(48)
	u.mu.Lock()
	lines := append([]string(nil), u.logL...)
	u.mu.Unlock()
	lh := px(19)
	h := max(px(200), len(lines)*lh+px(28))
	q.box(x, y, w, h, px(12), argb(255, 5, 8, 16), argb(255, 5, 8, 16), false, kLine)
	f := u.font("Consolas", 12, false)
	// The log stays left to right in every language.
	saved := q.rtl
	q.rtl = false
	lx := x
	if saved {
		lx = q.w - x - w
	}
	for i, l := range lines {
		ly := y + px(14) + i*lh
		q.text(l, lx+px(14), ly, w-px(28), lh, f, argb(255, 185, 198, 226), aStart, false, true)
	}
	q.rtl = saved
	y += h
	return y - y0
}

func (u *ui) pageAbout(q *pnt, s *uiSnap, x, y, w int) int {
	y0 := y
	px := u.px
	gap := px(16)
	cw := (w - gap) / 2
	pad := px(22)
	df := u.font("Segoe UI", 14, false)
	_, ah := q.measure(u.t("aboutTxt"), df, cw-2*pad, true)
	_, lh := q.measure(u.t("licTxt"), df, cw-2*pad, true)
	h := max(px(330)+ah, px(150)+lh)
	q.card(x, y, cw, h, "")
	q.flag(x+(cw-px(150))/2, y+px(24), px(150))
	bw := px(220)
	q.gradText("ITZBINAR", x+(cw-bw)/2, y+px(134), px(36), true)
	q.text("v"+s.Version, x, y+px(186), cw, px(22), u.font("Segoe UI", 13, false), kDim, aCenter, false, true)
	q.text(u.t("aboutTxt"), x+pad, y+px(216), cw-2*pad, ah, df, kMuted, aCenter, true, false)
	by := y + px(232) + ah
	b1 := "Telegram · itz_binar01"
	b2 := "TikTok · itz._.binar"
	f := u.font("Segoe UI Semibold", 14, false)
	w1, _ := q.measure(b1, f, 1000, false)
	w2, _ := q.measure(b2, f, 1000, false)
	tw := w1 + w2 + px(64) + px(10)
	bx := x + (cw-tw)/2
	bx += q.button(b1, bx, by, 0, px(42), bPrimary, false, false, func() { u.act("openUrl", map[string]any{"url": "https://t.me/itz_binar01"}, "") }) + px(10)
	q.button(b2, bx, by, 0, px(42), bNormal, false, false, func() { u.act("openUrl", map[string]any{"url": "https://www.tiktok.com/@itz._.binar"}, "") })
	x2 := x + cw + gap
	q.card(x2, y, cw, h, u.t("licenses"))
	q.text(u.t("licTxt"), x2+pad, y+px(46), cw-2*pad, lh, df, kMuted, aStart, true, false)
	ly := y + px(60) + lh
	links := []struct{ label, url string }{
		{"github.com/itz-binar/larp", "https://github.com/itz-binar/larp"},
		{"github.com/larpcity/larp", "https://github.com/larpcity/larp"},
		{"GPL-3.0", "https://www.gnu.org/licenses/gpl-3.0.html"},
	}
	lx := x2 + pad
	for _, l := range links {
		l := l
		lw := q.button(l.label, lx, ly, 0, px(34), bNormal, true, false, func() { u.act("openUrl", map[string]any{"url": l.url}, "") })
		lx += lw + px(8)
		if lx > x2+cw-px(200) {
			lx, ly = x2+pad, ly+px(42)
		}
	}
	y += h
	return y - y0
}

// screenshots draws every page in English and Kurdish into PNG files in dir (a check of the
// window's look on a machine nobody watches: ITZBINAR.exe --screenshots <dir>).
func (p paths) screenshots(dir string) error {
	gdipStart()
	_ = os.MkdirAll(dir, 0o755)
	g := &gui{p: p, quit: make(chan struct{}), start: time.Now()}
	u := &ui{g: g, hover: -1, fonts: map[string]uintptr{}, dpi: 1, w: 1320, h: 860}
	theUI = u
	u.gather(true)
	screen, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("GetDC").Call(0)
	for _, lang := range []string{"en", "ckb"} {
		u.lang = lang
		u.dropFonts()
		for _, pg := range uiPages {
			u.page, u.scroll = pg.id, 0
			if pg.id == "logs" {
				u.logL = TailLines(filepath.Join(p.logs, "play.log"), 60)
			}
			mem, _, _ := pCreateCompatibleDC.Call(screen)
			bmp, _, _ := pCreateCompatibleBitmap.Call(screen, uintptr(u.w), uintptr(u.h))
			old, _, _ := pSelectObject.Call(mem, bmp)
			u.frame(mem)
			pSelectObject.Call(mem, old)
			var img uintptr
			pGdipCreateBitmapFromHBITMAP.Call(bmp, 0, uintptr(unsafe.Pointer(&img)))
			clsid := [16]byte{0x06, 0xF4, 0x7C, 0x55, 0x04, 0x1A, 0xD3, 0x11, 0x9A, 0x73, 0x00, 0x00, 0xF8, 0x1E, 0xF3, 0x2E} // PNG
			out := filepath.Join(dir, fmt.Sprintf("%s-%s.png", lang, pg.id))
			r, _, _ := pGdipSaveImageToFile.Call(img, uintptr(unsafe.Pointer(u16(out))), uintptr(unsafe.Pointer(&clsid[0])), 0)
			pGdipDisposeImage.Call(img)
			pDeleteObject.Call(bmp)
			pDeleteDC.Call(mem)
			if r != 0 {
				return fmt.Errorf("saving %s: GDI+ status %d", out, r)
			}
		}
	}
	return nil
}
