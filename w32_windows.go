//go:build windows

// The Win32 and GDI+ calls ITZBINAR's window is drawn with: straight through the system DLLs,
// no HTML, no browser, no cgo.
package main

import (
	"math"
	"syscall"
	"unsafe"
)

var (
	gdi32     = syscall.NewLazyDLL("gdi32.dll")
	gdiplus   = syscall.NewLazyDLL("gdiplus.dll")
	dwmapi    = syscall.NewLazyDLL("dwmapi.dll")
	shcore    = syscall.NewLazyDLL("shcore.dll")
	kernel32w = kernel32

	pRegisterClassExW          = user32.NewProc("RegisterClassExW")
	pCreateWindowExW           = user32.NewProc("CreateWindowExW")
	pDefWindowProcW            = user32.NewProc("DefWindowProcW")
	pGetMessageW               = user32.NewProc("GetMessageW")
	pTranslateMessage          = user32.NewProc("TranslateMessage")
	pDispatchMessageW          = user32.NewProc("DispatchMessageW")
	pPostQuitMessage           = user32.NewProc("PostQuitMessage")
	pPostMessageW              = user32.NewProc("PostMessageW")
	pBeginPaint                = user32.NewProc("BeginPaint")
	pEndPaint                  = user32.NewProc("EndPaint")
	pInvalidateRect            = user32.NewProc("InvalidateRect")
	pGetClientRect             = user32.NewProc("GetClientRect")
	pSetTimer                  = user32.NewProc("SetTimer")
	pLoadCursorW               = user32.NewProc("LoadCursorW")
	pSetCursor                 = user32.NewProc("SetCursor")
	pTrackMouseEvent           = user32.NewProc("TrackMouseEvent")
	pCreatePopupMenu           = user32.NewProc("CreatePopupMenu")
	pAppendMenuW               = user32.NewProc("AppendMenuW")
	pTrackPopupMenuEx          = user32.NewProc("TrackPopupMenuEx")
	pDestroyMenu               = user32.NewProc("DestroyMenu")
	pClientToScreen            = user32.NewProc("ClientToScreen")
	pMessageBoxW               = user32.NewProc("MessageBoxW")
	pFindWindowW               = user32.NewProc("FindWindowW")
	pShowWindowW               = user32.NewProc("ShowWindow")
	pIsIconic                  = user32.NewProc("IsIconic")
	pUpdateWindow              = user32.NewProc("UpdateWindow")
	pGetDpiForWindow           = user32.NewProc("GetDpiForWindow")
	pSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	pCreateIconFromResourceEx  = user32.NewProc("CreateIconFromResourceEx")
	pSendMessageW              = user32.NewProc("SendMessageW")
	pSetWindowPos              = user32.NewProc("SetWindowPos")
	pGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	pDestroyWindow             = user32.NewProc("DestroyWindow")

	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pDeleteDC               = gdi32.NewProc("DeleteDC")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pCreateFontW            = gdi32.NewProc("CreateFontW")
	pSetTextColor           = gdi32.NewProc("SetTextColor")
	pSetBkMode              = gdi32.NewProc("SetBkMode")
	pDrawTextW              = user32.NewProc("DrawTextW")
	pIntersectClipRect      = gdi32.NewProc("IntersectClipRect")
	pSelectClipRgn          = gdi32.NewProc("SelectClipRgn")
	pSaveDC                 = gdi32.NewProc("SaveDC")
	pRestoreDC              = gdi32.NewProc("RestoreDC")

	pGdiplusStartup                             = gdiplus.NewProc("GdiplusStartup")
	pGdipCreateFromHDC                          = gdiplus.NewProc("GdipCreateFromHDC")
	pGdipDeleteGraphics                         = gdiplus.NewProc("GdipDeleteGraphics")
	pGdipSetSmoothingMode                       = gdiplus.NewProc("GdipSetSmoothingMode")
	pGdipSetPixelOffsetMode                     = gdiplus.NewProc("GdipSetPixelOffsetMode")
	pGdipCreateSolidFill                        = gdiplus.NewProc("GdipCreateSolidFill")
	pGdipCreateLineBrushI                       = gdiplus.NewProc("GdipCreateLineBrushI")
	pGdipDeleteBrush                            = gdiplus.NewProc("GdipDeleteBrush")
	pGdipCreatePen1                             = gdiplus.NewProc("GdipCreatePen1")
	pGdipDeletePen                              = gdiplus.NewProc("GdipDeletePen")
	pGdipCreatePath                             = gdiplus.NewProc("GdipCreatePath")
	pGdipDeletePath                             = gdiplus.NewProc("GdipDeletePath")
	pGdipAddPathArcI                            = gdiplus.NewProc("GdipAddPathArcI")
	pGdipClosePathFigure                        = gdiplus.NewProc("GdipClosePathFigure")
	pGdipFillPath                               = gdiplus.NewProc("GdipFillPath")
	pGdipDrawPath                               = gdiplus.NewProc("GdipDrawPath")
	pGdipFillEllipseI                           = gdiplus.NewProc("GdipFillEllipseI")
	pGdipDrawEllipseI                           = gdiplus.NewProc("GdipDrawEllipseI")
	pGdipFillRectangleI                         = gdiplus.NewProc("GdipFillRectangleI")
	pGdipFillPolygonI                           = gdiplus.NewProc("GdipFillPolygonI")
	pGdipDrawLineI                              = gdiplus.NewProc("GdipDrawLineI")
	pGdipCreateFontFamilyName                   = gdiplus.NewProc("GdipCreateFontFamilyFromName")
	pGdipDeleteFontFamily                       = gdiplus.NewProc("GdipDeleteFontFamily")
	pGdipAddPathStringI                         = gdiplus.NewProc("GdipAddPathStringI")
	pGdipGetPathWorldBoundsI                    = gdiplus.NewProc("GdipGetPathWorldBoundsI")
	pGdipCreateStringFormat                     = gdiplus.NewProc("GdipCreateStringFormat")
	pGdipDeleteStringFormat                     = gdiplus.NewProc("GdipDeleteStringFormat")
	pGdipCreatePathGradientI                    = gdiplus.NewProc("GdipCreatePathGradientFromPath")
	pGdipSetPathGradientCenterColor             = gdiplus.NewProc("GdipSetPathGradientCenterColor")
	pGdipSetPathGradientSurroundColorsWithCount = gdiplus.NewProc("GdipSetPathGradientSurroundColorsWithCount")
	pGdipAddPathEllipseI                        = gdiplus.NewProc("GdipAddPathEllipseI")
	pGdipCreateBitmapFromHBITMAP                = gdiplus.NewProc("GdipCreateBitmapFromHBITMAP")
	pGdipSaveImageToFile                        = gdiplus.NewProc("GdipSaveImageToFile")
	pGdipDisposeImage                           = gdiplus.NewProc("GdipDisposeImage")

	pDwmSetWindowAttribute    = dwmapi.NewProc("DwmSetWindowAttribute")
	pGetUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")
)

const (
	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmSetCursor     = 0x0020
	wmGetMinMaxInfo = 0x0024
	wmTimer         = 0x0113
	wmMouseMove     = 0x0200
	wmLButtonDown   = 0x0201
	wmLButtonUp     = 0x0202
	wmMouseWheel    = 0x020A
	wmMouseLeave    = 0x02A3
	wmDpiChanged    = 0x02E0
	wmKeyDown       = 0x0100
	wmApp           = 0x8000
	wmSetIcon       = 0x0080
)

type wRect struct{ L, T, R, B int32 }
type wPoint struct{ X, Y int32 }
type wMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      wPoint
	Private uint32
}
type wPaint struct {
	Hdc       uintptr
	Erase     int32
	Paint     wRect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}
type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}
type trackMouse struct {
	Size      uint32
	Flags     uint32
	Track     uintptr
	HoverTime uint32
	_         uint32
}
type minMaxInfo struct {
	Reserved, MaxSize, MaxPosition, MinTrackSize, MaxTrackSize wPoint
}

func u16(s string) *uint16  { p, _ := syscall.UTF16PtrFromString(s); return p }
func f32(v float64) uintptr { return uintptr(math.Float32bits(float32(v))) }

// argb packs a colour for GDI+.
func argb(a, r, g, b uint8) uint32 { return uint32(a)<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b) }

// colorref packs one for GDI (0x00BBGGRR).
func colorref(c uint32) uintptr { return uintptr((c>>16)&0xFF | (c & 0xFF00) | (c&0xFF)<<16) }

var gdipToken uintptr

func gdipStart() {
	in := struct {
		Version uint32
		_       uint32
		Debug   uintptr
		NoBg    int32
		NoCodec int32
	}{Version: 1}
	pGdiplusStartup.Call(uintptr(unsafe.Pointer(&gdipToken)), uintptr(unsafe.Pointer(&in)), 0)
}
