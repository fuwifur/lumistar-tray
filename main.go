//go:build windows

// Lumistar: a small brightness and volume flyout for the Windows system tray.
// Pure Go, standard library only. The panel is a native window drawn with GDI+.
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"lumistar/internal/geom"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = sysDLL("user32.dll")
	gdi32    = sysDLL("gdi32.dll")
	gdiplus  = sysDLL("gdiplus.dll")
	shell32  = sysDLL("shell32.dll")
	kernel32 = sysDLL("kernel32.dll")
	dxva2    = sysDLL("dxva2.dll")
	ole32    = sysDLL("ole32.dll")
	dwmapi   = sysDLL("dwmapi.dll")
	advapi32 = sysDLL("advapi32.dll")

	pRegisterClass = user32.NewProc("RegisterClassExW")
	pCreateWindow  = user32.NewProc("CreateWindowExW")
	pDefProc       = user32.NewProc("DefWindowProcW")
	pGetMessage    = user32.NewProc("GetMessageW")
	pTranslate     = user32.NewProc("TranslateMessage")
	pDispatch      = user32.NewProc("DispatchMessageW")
	pCursor        = user32.NewProc("GetCursorPos")
	pMetrics       = user32.NewProc("GetSystemMetrics")
	pCreateMenu    = user32.NewProc("CreatePopupMenu")
	pAppendMenu    = user32.NewProc("AppendMenuW")
	pTrackMenu     = user32.NewProc("TrackPopupMenu")
	pDestroyMenu   = user32.NewProc("DestroyMenu")
	pSetFG         = user32.NewProc("SetForegroundWindow")
	pLoadImage     = user32.NewProc("LoadImageW")
	pLoadCursor    = user32.NewProc("LoadCursorW")
	pEnumMonitors  = user32.NewProc("EnumDisplayMonitors")
	pBeginPaint    = user32.NewProc("BeginPaint")
	pEndPaint      = user32.NewProc("EndPaint")
	pInvalidate    = user32.NewProc("InvalidateRect")
	pShowWindow    = user32.NewProc("ShowWindow")
	pSetWindowPos  = user32.NewProc("SetWindowPos")
	pSetCapture    = user32.NewProc("SetCapture")
	pReleaseCap    = user32.NewProc("ReleaseCapture")
	pDrawText      = user32.NewProc("DrawTextW")
	pFillRect      = user32.NewProc("FillRect")
	pMonFromPt     = user32.NewProc("MonitorFromPoint")
	pMonInfo       = user32.NewProc("GetMonitorInfoW")
	pPostMessage   = user32.NewProc("PostMessageW")
	pFindWindow    = user32.NewProc("FindWindowW")
	pAllowSetFG    = user32.NewProc("AllowSetForegroundWindow")
	pRegMessage    = user32.NewProc("RegisterWindowMessageW")
	pSetDPIAware   = user32.NewProc("SetProcessDPIAware")
	pGetDPI        = user32.NewProc("GetDpiForSystem")
	pIsVisible     = user32.NewProc("IsWindowVisible")
	pDwmAttr       = dwmapi.NewProc("DwmSetWindowAttribute")
	pDwmFlush      = dwmapi.NewProc("DwmFlush")
	pUpdateWindow  = user32.NewProc("UpdateWindow")

	pCompatDC   = gdi32.NewProc("CreateCompatibleDC")
	pCompatBmp  = gdi32.NewProc("CreateCompatibleBitmap")
	pSelect     = gdi32.NewProc("SelectObject")
	pDeleteObj  = gdi32.NewProc("DeleteObject")
	pDeleteDC   = gdi32.NewProc("DeleteDC")
	pBitBlt     = gdi32.NewProc("BitBlt")
	pCreateFont = gdi32.NewProc("CreateFontW")
	pSolidBrush = gdi32.NewProc("CreateSolidBrush")
	pBkMode     = gdi32.NewProc("SetBkMode")
	pTextColor  = gdi32.NewProc("SetTextColor")

	pGdipStart    = gdiplus.NewProc("GdiplusStartup")
	pGdipGraphics = gdiplus.NewProc("GdipCreateFromHDC")
	pGdipDelGfx   = gdiplus.NewProc("GdipDeleteGraphics")
	pGdipSmooth   = gdiplus.NewProc("GdipSetSmoothingMode")
	pGdipFill     = gdiplus.NewProc("GdipCreateSolidFill")
	pGdipDelBrush = gdiplus.NewProc("GdipDeleteBrush")
	pGdipRect     = gdiplus.NewProc("GdipFillRectangleI")
	pGdipEllipse  = gdiplus.NewProc("GdipFillEllipseI")
	pGdipPolygon  = gdiplus.NewProc("GdipFillPolygonI")

	pNotify      = shell32.NewProc("Shell_NotifyIconW")
	pModule      = kernel32.NewProc("GetModuleHandleW")
	pMutex       = kernel32.NewProc("CreateMutexW")
	pNumPhys     = dxva2.NewProc("GetNumberOfPhysicalMonitorsFromHMONITOR")
	pGetPhys     = dxva2.NewProc("GetPhysicalMonitorsFromHMONITOR")
	pDestroyPhys = dxva2.NewProc("DestroyPhysicalMonitors")
	pGetBright   = dxva2.NewProc("GetMonitorBrightness")
	pSetBright   = dxva2.NewProc("SetMonitorBrightness")
	pCoInit      = ole32.NewProc("CoInitializeEx")
	pCoCreate    = ole32.NewProc("CoCreateInstance")
)

// call runs a Win32 function. A function the running Windows does not have returns 0 instead of crashing.
// callErr is like call, but it also returns the Windows error reported by that same call.
func callErr(p *syscall.LazyProc, a ...uintptr) (uintptr, error) {
	if err := p.Find(); err != nil {
		return 0, err
	}
	r, _, err := p.Call(a...)
	return r, err
}

func call(p *syscall.LazyProc, a ...uintptr) uintptr {
	if err := p.Find(); err != nil {
		diagLog("ERROR", "system", "%s is not available: %v", p.Name, err)
		return 0
	}
	r, _, _ := p.Call(a...)
	return r
}

// ptr hands a Go pointer to Windows. Storing it in escapeSink forces the object onto the heap, where it can never move.
// (A stack variable could be moved by Go while Windows still writes to its old address, which corrupts memory.)
func ptr[T any](v *T) uintptr {
	atomic.StorePointer(&escapeSink, unsafe.Pointer(v))
	return uintptr(unsafe.Pointer(v))
}
func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func iu(v int) uintptr     { return uintptr(int32(v)) }

// utf16z returns s as zero-terminated UTF-16.
func utf16z(s string) []uint16 { u, _ := syscall.UTF16FromString(s); return u }

const (
	wmTray = 0x8001
	wmDone = 0x8002
	wmShow = 0x8003 // sent by a second start of the program
)

type point struct{ x, y int32 }
type rect struct{ l, t, r, b int32 }
type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}
type wndClass struct {
	size       uint32
	style      uint32
	proc       uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menu       *uint16
	class      *uint16
	iconSm     uintptr
}
type guid struct {
	d1 uint32
	d2 uint16
	d3 uint16
	d4 [8]byte
}
type notifyIconData struct {
	size     uint32
	hwnd     uintptr
	id       uint32
	flags    uint32
	callback uint32
	icon     uintptr
	tip      [128]uint16
	state    uint32
	stateMsk uint32
	info     [256]uint16
	timeout  uint32
	title    [64]uint16
	infoFlag uint32
	guid     guid
	balloon  uintptr
}
type paintStruct struct {
	hdc      uintptr
	erase    int32
	rc       rect
	restore  int32
	incUpd   int32
	reserved [32]byte
}
type monitorInfo struct {
	size    uint32
	monitor rect
	work    rect
	flags   uint32
}

var (
	hwnd                   uintptr
	nid                    notifyIconData
	scale                  = 100
	fonts                  [5]uintptr
	deactivatedAt          time.Time // when a click elsewhere last closed the panel
	trayPressed, trayOpen  bool      // the tray icon is held down; the panel was open when it was pressed
	taskbarMsg             uint32
	drag                   string
	curX, curY, curW, curH int
	sClass                 = u16("LumistarPanel")
	sOpen                  = u16("Open Lumistar")
	sQuit                  = u16("Quit")
)

func px(v int) int { return v * scale / 100 }

// ---------------------------------------------------------------- state

type dispState struct {
	name     string
	val      int
	mon      int
	internal bool
}

var (
	mu         sync.Mutex
	disp       []dispState
	loaded     bool
	vol        int
	muted      bool
	theme      int
	themesPage bool
	autostart  bool
	night      bool
	awake      bool
	nightSaved []int
	help       bool
	langPage   bool
	langPg     int
	micMuted   bool
)

const nightLevel = 20

type snapshot struct {
	disp                                                                         []dispState
	loaded, muted, autostart, night, awake, help, langPage, micMuted, themesPage bool
	vol, lang, langPg, theme                                                     int
}

func snap() snapshot {
	mu.Lock()
	defer mu.Unlock()
	return snapshot{disp: append([]dispState(nil), disp...), loaded: loaded, muted: muted, theme: theme, themesPage: themesPage,
		autostart: autostart, night: night, awake: awake, help: help, langPage: langPage, langPg: langPg, micMuted: micMuted, vol: vol, lang: lang}
}

// All settings live in %USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar, whichever folder Lumistar was installed to.

// loadSettings reads the theme and the language from settings.txt.
func loadSettings() {
	b, _ := os.ReadFile(settingsPath())
	text := string(b)
	settingsMu.Lock()
	defer settingsMu.Unlock()
	theme = themeFromText(text)
	code := settingValue(text, "language")
	for i, l := range langs {
		if l.code == code {
			lang = i
		}
	}
}

// settingValue returns the value of a "key=value" line, or "" when there is none.
func settingValue(text, key string) string {
	for line := range strings.SplitSeq(text, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return v
		}
	}
	return ""
}

// saveSettings writes both settings (theme and language) to settings.txt.
// settingsFileMu serializes writes to settings.txt, because several goroutines can save at once.
var settingsFileMu sync.Mutex

func saveSettings() {
	settingsFileMu.Lock()
	defer settingsFileMu.Unlock()
	settingsMu.RLock()
	t := "theme=" + themeKeys[theme] + "\r\n"
	t += "language=" + langs[lang].code + "\r\n"
	settingsMu.RUnlock()
	p := settingsPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		diagLog("ERROR", "settings", "cannot create the data folder: %v", err)
		return
	}
	if err := os.WriteFile(p, []byte(t), 0o644); err != nil {
		diagLog("ERROR", "settings", "cannot save settings.txt: %v", err)
	}
}

var busy atomic.Bool

// settingsMu guards theme and lang, which the settings writer reads on other goroutines.
var settingsMu sync.RWMutex

// refreshMu guards the refresh requests that arrive while a refresh is running.
var (
	refreshMu         sync.Mutex
	refreshWanted     bool
	refreshWantedFull bool
)

func refresh(full bool) {
	if !busy.CompareAndSwap(false, true) {
		refreshMu.Lock()
		refreshWanted = true
		refreshWantedFull = refreshWantedFull || full
		refreshMu.Unlock()
		return
	}
	go func() {
		defer func() {
			busy.Store(false)
			refreshMu.Lock()
			again, againFull := refreshWanted, refreshWantedFull
			refreshWanted, refreshWantedFull = false, false
			refreshMu.Unlock()
			if again {
				refresh(againFull)
			}
		}()
		defer guard()
		if full {
			enumerateDisplays()
		} else {
			readValues()
		}
		v, m := getVolume()
		mm, mok := getMic()
		a := full && autostartOn()
		mu.Lock()
		vol, muted, loaded = v, m, true
		if full {
			autostart = a
		}
		if mok {
			micMuted = mm
		}
		mu.Unlock()
		call(pPostMessage, hwnd, wmDone, 0, 0)
	}()
}

// Applies only the newest value for each key, so fast slider drags never queue up.
var (
	pendMu  sync.Mutex
	pending = map[string]*int{}
)

func latest(key string, v int, f func(int)) {
	pendMu.Lock()
	if p, ok := pending[key]; ok {
		*p = v
		pendMu.Unlock()
		return
	}
	pending[key] = &v
	pendMu.Unlock()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logPanic(r)
				pendMu.Lock()
				delete(pending, key)
				pendMu.Unlock()
			}
		}()
		for {
			pendMu.Lock()
			cur := *pending[key]
			pendMu.Unlock()
			f(cur)
			pendMu.Lock()
			if *pending[key] == cur {
				delete(pending, key)
				pendMu.Unlock()
				return
			}
			pendMu.Unlock()
		}
	}()
}

// ---------------------------------------------------------------- main + tray

func main() {
	runtime.LockOSThread()
	if _, _, e := pMutex.Call(0, 0, strPtr("Lumistar.SingleInstance")); e == syscall.Errno(183) {
		showRunningPanel()
		return
	}
	call(pSetDPIAware)
	dpi := int(call(pGetDPI))
	if dpi > 0 {
		scale = dpi * 100 / 96
	}
	loadSettings()
	repairAutostart()
	ensureDataFiles()
	startupDiagnostics()
	go audioLoop()

	var token uintptr
	in := [4]uintptr{1, 0, 0, 0}
	call(pGdipStart, ptr(&token), ptr(&in), 0)
	call(pGdipBitmap, 128, 128, 128*4, 0x26200A, uintptr(unsafe.Pointer(&starRaw[0])), ptr(&starImg))
	call(pGdipBitmap, 64, 64, 64*4, 0x26200A, uintptr(unsafe.Pointer(&ghWhiteRaw[0])), ptr(&ghWhiteImg))
	call(pGdipBitmap, 64, 64, 64*4, 0x26200A, uintptr(unsafe.Pointer(&ghDarkRaw[0])), ptr(&ghDarkImg))
	call(pGdipBitmap, 64, 64, 64*4, 0x26200A, uintptr(unsafe.Pointer(&claudeRaw[0])), ptr(&claudeImg))
	loadFlags()

	mkFont := func(h, weight int) uintptr {
		return call(pCreateFont, iu(-px(h)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, strPtr("Segoe UI"))
	}
	fonts = [5]uintptr{mkFont(14, 400), mkFont(15, 600), mkFont(12, 600), mkFont(12, 400), mkFont(11, 600)}

	inst := call(pModule, 0)
	big := call(pLoadImage, inst, 1, 1, call(pMetrics, 11), call(pMetrics, 12), 0)
	small := call(pLoadImage, inst, 1, 1, call(pMetrics, 49), call(pMetrics, 50), 0)
	wc := wndClass{instance: inst, class: sClass, icon: big, iconSm: small,
		cursor: call(pLoadCursor, 0, 32512), proc: syscall.NewCallback(wndProc)}
	wc.size = uint32(unsafe.Sizeof(wc))
	call(pRegisterClass, ptr(&wc))
	// Tool window: never appears on the taskbar or in Alt+Tab.
	hwnd = call(pCreateWindow, 0x88, uintptr(unsafe.Pointer(sClass)), strPtr("Lumistar"),
		0x80000000, 0, 0, uintptr(px(320)), 100, 0, 0, inst, 0)
	round := int32(2)
	call(pDwmAttr, hwnd, 33, ptr(&round), 4)
	setDwmFlag(3, true)
	taskbarMsg = uint32(call(pRegMessage, strPtr("TaskbarCreated")))
	registerHotkeys()
	startMicLock()
	go func() {
		defer guard()
		muteGuard()
	}()

	nid.size = uint32(unsafe.Sizeof(nid))
	nid.hwnd, nid.id, nid.flags, nid.callback, nid.icon = hwnd, 1, 0x7, wmTray, small
	copy(nid.tip[:], utf16z("Lumistar"))
	call(pNotify, 0, ptr(&nid))
	setTrayIcon(theme)

	refresh(true)
	var m msg
	for int32(call(pGetMessage, ptr(&m), 0, 0, 0)) > 0 {
		call(pTranslate, ptr(&m))
		call(pDispatch, ptr(&m))
	}
}

func wndProc(h, m, wp, lp uintptr) uintptr {
	defer guard()
	switch m {
	case wmTray:
		switch uint32(lp) {
		case 0x201, 0x203: // pressed, also the second press of a double click
			// Pressing the icon takes the focus away and closes the panel before the button is released,
			// so remember here whether it was open. Every click then toggles it, however fast they come.
			trayPressed = true
			trayOpen = call(pIsVisible, hwnd) != 0 || time.Since(deactivatedAt) < 250*time.Millisecond
			deactivatedAt = time.Time{}
		case 0x202:
			open := call(pIsVisible, hwnd) != 0
			if trayPressed {
				open, trayPressed = trayOpen, false
			}
			if open {
				hidePanel()
			} else {
				showPanel()
			}
		case 0x205:
			showMenu()
		}
		return 0
	case 0x111:
		switch wp & 0xFFFF {
		case 1:
			showPanel()
		case 2:
			quit()
		}
		return 0
	case 0x20A: // mouse wheel scrolls the help page when it is taller than the screen
		mu.Lock()
		onHelp := help
		mu.Unlock()
		if onHelp {
			helpScroll = max(helpScroll-int(int16(wp>>16))*px(40)/120, 0)
			call(pInvalidate, hwnd, 0, 0)
		}
		return 0
	case 0x14:
		return 1
	case 0xF:
		paint()
		return 0
	case 0x201:
		mouseDown(lp)
		return 0
	case 0x200:
		if drag != "" {
			mouseMove(lp)
		}
		return 0
	case 0x202:
		drag = ""
		call(pReleaseCap)
		return 0
	case 0x100:
		if wp == 0x1B {
			hidePanel()
		} else {
			keyDown(wp)
		}
		return 0
	case 0x6:
		if wp&0xFFFF == 0 && call(pIsVisible, hwnd) != 0 {
			hidePanel()
			deactivatedAt = time.Now()
		}
	case 0x16: // WM_ENDSESSION: Windows is shutting down or signing out
		if wp != 0 {
			restoreNight()
			leaveMicForExit()
		}
		return 0
	case 0x10: // WM_CLOSE: exit cleanly instead of leaving a process without a window
		quit()
		return 0
	case 0x215: // WM_CAPTURECHANGED: the drag ends when another window takes the mouse
		drag = ""
		return 0
	case wmShow:
		if call(pIsVisible, hwnd) == 0 {
			showPanel()
		}
		return 0
	case wmDone:
		mu.Lock()
		if presetDisp >= len(disp) { // the selected display was unplugged
			presetDisp = -1
		}
		mu.Unlock()
		if call(pIsVisible, hwnd) != 0 {
			relayout()
		}
		call(pInvalidate, hwnd, 0, 0)
		return 0
	case 0x218: // WM_POWERBROADCAST
		if wp == 0x12 { // resumed from sleep: the old monitor handles may no longer work
			refresh(true)
		}
	case 0x7E:
		refresh(true)
		return 0
	case 0x312: // WM_HOTKEY
		hotkey(wp)
		return 0
	}
	if taskbarMsg != 0 && uint32(m) == taskbarMsg {
		call(pNotify, 0, ptr(&nid))
		return 0
	}
	return call(pDefProc, h, m, wp, lp)
}

func showMenu() {
	var pt point
	call(pCursor, ptr(&pt))
	h := call(pCreateMenu)
	call(pAppendMenu, h, 0, 1, uintptr(unsafe.Pointer(sOpen)))
	call(pAppendMenu, h, 0, 2, uintptr(unsafe.Pointer(sQuit)))
	call(pSetFG, hwnd)
	call(pTrackMenu, h, 0x22, iu(int(pt.x)), iu(int(pt.y)), 0, hwnd, 0)
	call(pPostMessage, hwnd, 0, 0, 0) // WM_NULL, required after TrackPopupMenu from a tray icon
	call(pDestroyMenu, h)
}

func hidePanel() {
	if drag != "" {
		drag = ""
		call(pReleaseCap)
	}
	call(pShowWindow, hwnd, 0)
	mu.Lock()
	help = false
	langPage, langPg, helpScroll = false, 0, 0
	themesPage = false
	mu.Unlock()
}

// setDwmFlag sets a yes-or-no window attribute: 3 turns off the show and hide animation, 13 cloaks the window.
func setDwmFlag(attr uintptr, on bool) {
	v := int32(0)
	if on {
		v = 1
	}
	call(pDwmAttr, hwnd, attr, ptr(&v), 4)
}

func showPanel() {
	var pt point
	call(pCursor, ptr(&pt))
	var mi monitorInfo
	mi.size = uint32(unsafe.Sizeof(mi))
	hm := call(pMonFromPt, uintptr(uint32(pt.x))|uintptr(uint32(pt.y))<<32, 2)
	call(pMonInfo, hm, ptr(&mi))
	workH = int(mi.work.b-mi.work.t) - px(24)
	st := snap()
	_, h := build(st)
	w := panelW(st.help)
	x := min(max(int(pt.x)-w/2, int(mi.work.l)+px(8)), int(mi.work.r)-w-px(8))
	y := int(mi.work.b) - h - px(12)
	if int(pt.y) < int(mi.work.t) { // taskbar at the top
		y = int(mi.work.t) + px(12)
	}
	curX, curY, curW, curH = x, y, w, h
	focusID, kbdFocus = "", false
	// Stay cloaked (invisible) until the content is painted, so no empty outline appears first.
	setDwmFlag(13, true)
	call(pSetWindowPos, hwnd, ^uintptr(0), iu(x), iu(y), uintptr(w), iu(h), 0x40)
	call(pInvalidate, hwnd, 0, 0)
	call(pUpdateWindow, hwnd)
	call(pDwmFlush)
	setDwmFlag(13, false)
	call(pSetFG, hwnd)
	refresh(false)
}

func quit() {
	call(pNotify, 2, ptr(&nid))
	restoreNight()
	leaveMicForExit()
	os.Exit(0)
}

// ---------------------------------------------------------------- layout

const (
	kCard = iota
	kText
	kSlider
	kButton
	kCheck
	kStar
	kLink
	kBadge
)
const (
	tLeft   = 0x4 | 0x20 | 0x8000 | 0x800
	tRight  = 0x2 | 0x4 | 0x20 | 0x800
	tCenter = 0x1 | 0x4 | 0x20 | 0x800 | 0x8000
	tWrap   = 0x10 | 0x800
)

type item struct {
	kind  int
	r     rect
	text  string
	id    string
	flags uintptr
	font  int
	col   int // 0 text, 1 muted, 2 white
	on    bool
	icon  int
	flag  string
	fontH uintptr
	hit   int32 // check box: the right edge of the area that reacts to a click
}

func rc(l, t, r, b int) rect { return rect{int32(l), int32(t), int32(r), int32(b)} }

// isIconBtn reports a button that shows only a picture (no text).
func isIconBtn(b item) bool { return b.icon != 0 && b.text == "" }

func btnWidth(b item, minW, pad int) int {
	if isIconBtn(b) {
		return px(38)
	}
	return max(minW, textW(b.font, b.text)+pad)
}

// rightRowMin places buttons from the right edge going left. If the row would reach minLeft (the title),
// the buttons are made narrower so nothing overlaps. It returns the left edge of the row.
func rightRowMin(it []item, right, y, h, gap, minLeft int, bs []item) ([]item, int) {
	fixed := isIconBtn
	widths := func(minW, pad int) ([]int, int) {
		ws := make([]int, len(bs))
		total := gap * (len(bs) - 1)
		for i, b := range bs {
			ws[i] = btnWidth(b, minW, pad)
			total += ws[i]
		}
		return ws, total
	}
	ws, total := widths(px(54), px(22))
	if minLeft > 0 && right-total < minLeft {
		ws, total = widths(px(34), px(12))
	}
	if minLeft > 0 && right-total < minLeft {
		// Still too wide: shrink the text buttons evenly (their labels get an ellipsis) so nothing reaches the title.
		flex, fix := 0, 0
		for i, b := range bs {
			if fixed(b) {
				fix += ws[i]
			} else {
				flex += ws[i]
			}
		}
		fit := max(right-minLeft-gap*(len(bs)-1)-fix, px(24)*len(bs))
		for i, b := range bs {
			if !fixed(b) {
				ws[i] = max(px(24), ws[i]*fit/max(flex, 1))
			}
		}
	}
	x := right
	for i := len(bs) - 1; i >= 0; i-- {
		bs[i].r = rc(x-ws[i], y, x, y+h)
		it = append(it, bs[i])
		x -= ws[i] + gap
	}
	return it, x + gap
}

// leftRow places buttons from the left edge going right, shrinking them if the row would overflow.
func leftRow(it []item, left, right, y, h, gap int, bs []item) []item {
	ws := make([]int, len(bs))
	total := gap * (len(bs) - 1)
	for i, b := range bs {
		ws[i] = btnWidth(b, px(70), px(22))
		total += ws[i]
	}
	if total > right-left {
		total = gap * (len(bs) - 1)
		for i, b := range bs {
			ws[i] = btnWidth(b, px(34), px(12))
			total += ws[i]
		}
	}
	if total > right-left {
		sum, fit := total-gap*(len(bs)-1), right-left-gap*(len(bs)-1)
		for i := range ws {
			ws[i] = max(px(24), ws[i]*fit/max(sum, 1))
		}
	}
	x := left
	for i, b := range bs {
		b.r = rc(x, y, x+ws[i], y+h)
		it = append(it, b)
		x += ws[i] + gap
	}
	return it
}

func build(s snapshot) ([]item, int) {
	if s.help {
		return buildHelp()
	}
	if s.themesPage {
		return buildThemes(s)
	}
	if s.langPage {
		return buildLangPage(s)
	}
	var it []item
	W, pad, ip := panelW(false), px(16), px(14)
	y, bh := px(14), px(28)
	it = append(it, item{kind: kStar, r: rc(pad, y+px(1), pad+px(26), y+px(27))})
	it = append(it, item{kind: kText, r: rc(pad+px(34), y, pad+px(150), y+bh), text: "Lumistar", font: 1, flags: tLeft})
	subF := pickSubFont(textW(1, "Lumistar"))
	it = append(it, item{kind: kText, r: rc(pad+px(34), y+px(16), pad+px(34)+textW(1, "Lumistar"), y+px(38)), text: releaseText, col: 5, fontH: subF, flags: tLeft})
	it, _ = rightRowMin(it, W-pad, y, bh, px(6), pad+px(34)+textW(1, "Lumistar")+px(12), []item{
		{kind: kButton, id: "snip", icon: 11, flags: tCenter},
		{kind: kButton, id: "night", on: s.night, text: tx("night"), flags: tCenter},
		{kind: kButton, id: "themes", text: tx("themes"), flags: tCenter},
		{kind: kButton, id: "quit", text: tx("quit"), flags: tCenter},
	})
	y += bh + px(14)

	// Brightness card
	n := max(len(s.disp), 1)
	ch := px(34) + n*px(48) + px(8)
	if len(s.disp) >= 1 {
		ch += px(26) // the display selector row, shown for one display too
	}
	it = append(it, item{kind: kCard, r: rc(pad, y, W-pad, y+ch)})
	pw := 10*px(24) + 9*px(2)
	it = append(it, item{kind: kText, r: rc(pad+ip, y+px(10), W-pad-ip-pw-px(6), y+px(28)), text: tx("brightness"), font: 2, col: 1, flags: tLeft})
	it = append(it, presetItems("pb", W-pad-ip, y+px(6), func(v int) bool {
		if len(s.disp) == 0 {
			return false
		}
		for i, d := range s.disp {
			if (presetDisp < 0 || presetDisp == i) && d.val != v {
				return false
			}
		}
		return true
	})...)
	if len(s.disp) >= 1 {
		sy := y + px(34) + n*px(48) + px(4)
		x := pad + ip
		it = append(it, item{kind: kButton, id: "ds-1", font: 4, on: presetDisp < 0, text: tx("alldisp"), r: rc(x, sy, x+px(34), sy+px(20)), flags: tCenter})
		x += px(38)
		for i := range s.disp {
			it = append(it, item{kind: kButton, id: "ds" + strconv.Itoa(i), font: 4, on: presetDisp == i, text: strconv.Itoa(i + 1), r: rc(x, sy, x+px(22), sy+px(20)), flags: tCenter})
			x += px(26)
		}
	}
	ry := y + px(34)
	switch {
	case !s.loaded:
		it = append(it, item{kind: kText, r: rc(pad+ip, ry, W-pad-ip, ry+px(40)), text: tx("looking"), col: 1, flags: tWrap})
	case len(s.disp) == 0:
		it = append(it, item{kind: kText, r: rc(pad+ip, ry, W-pad-ip, ry+px(44)), text: tx("nodisp"), col: 1, flags: tWrap})
	}
	for i, d := range s.disp {
		name := d.name
		if d.internal {
			name = tx("builtin")
		}
		it = append(it, rowItems(pad+ip, W-pad-ip, ry, name, d.val, "b"+strconv.Itoa(i))...)
		ry += px(48)
	}
	y += ch + px(12)

	// Volume card
	ch = px(34) + px(48) + px(28) + px(12)
	it = append(it, item{kind: kCard, r: rc(pad, y, W-pad, y+ch)})
	it = append(it, item{kind: kText, r: rc(pad+ip, y+px(10), W-pad-ip-pw-px(6), y+px(28)), text: tx("volume"), font: 2, col: 1, flags: tLeft})
	it = append(it, presetItems("pv", W-pad-ip, y+px(6), func(v int) bool { return s.vol == v })...)
	ry = y + px(34)
	it = append(it, rowItems(pad+ip, W-pad-ip, ry, tx("speakers"), s.vol, "v")...)
	it = leftRow(it, pad+ip, W-pad-ip, ry+px(48), px(28), px(6), []item{
		{kind: kButton, id: "mute", icon: 6, on: s.muted, flags: tCenter},
		{kind: kButton, id: "mic", icon: 1, on: s.micMuted, flags: tCenter},
		{kind: kButton, id: "awake", on: s.awake, text: tx("awake"), flags: tCenter},
		{kind: kButton, id: "langs", text: tx("languages"), flags: tCenter},
		{kind: kButton, id: "soundset", icon: 7, flags: tCenter},
	})
	y += ch + px(14)

	// Footer: the "Launch at startup" box and three buttons. A long translation gets a line of its own.
	footer := []item{
		{kind: kButton, id: "help", text: tx("help"), flags: tCenter},
		{kind: kButton, id: "lock", text: tx("lock"), flags: tCenter},
		{kind: kButton, id: "off", text: tx("screenoff"), flags: tCenter},
	}
	labelEnd := pad + px(28) + textW(0, tx("launch"))
	buttonsW := px(6) * (len(footer) - 1)
	for _, b := range footer {
		buttonsW += btnWidth(b, px(54), px(22))
	}
	box := item{kind: kCheck, id: "auto", on: s.autostart, r: rc(pad, y, pad+px(18), y+px(18)), hit: int32(min(labelEnd, W-pad))}
	label := item{kind: kText, r: rc(pad+px(28), y-px(2), W-pad, y+px(20)), text: tx("launch"), col: 1, flags: tLeft}
	if labelEnd+px(12)+buttonsW > W-pad {
		it = append(it, box, label)
		y += px(30)
		it, _ = rightRowMin(it, W-pad, y, px(28), px(6), pad, footer)
		return it, y + px(28) + px(14)
	}
	var left int
	it = append(it, box)
	it, left = rightRowMin(it, W-pad, y-px(5), px(28), px(6), labelEnd+px(8), footer)
	label.r.r = int32(left - px(8))
	it = append(it, label)
	return it, y + px(20) + px(16)
}

const (
	langPages   = 6
	langPerPage = 16
)

// langGrid lays out langs[from:to] in two columns, in the exact order of the slice. Every button carries its flag.
// The English cell is split in two halves: EN US (left) and EN UK (right).
func langGrid(it []item, y, from, to int, s snapshot) ([]item, int) {
	W, pad := panelW(false), px(16)
	gap, rowH := px(8), px(38)
	colW := (W - 2*pad - gap) / 2
	for i := from; i < to; i++ {
		n := i - from
		x := pad + (n%2)*(colW+gap)
		yy := y + (n/2)*(rowH+gap)
		if langs[i].code == "en" {
			half := (colW - px(4)) / 2
			it = append(it, item{kind: kButton, id: "L" + strconv.Itoa(enUSIndex), on: s.lang == enUSIndex, text: langs[enUSIndex].name, flag: langs[enUSIndex].flag, flags: tCenter, r: rc(x, yy, x+half, yy+rowH)})
			it = append(it, item{kind: kButton, id: "L" + strconv.Itoa(i), on: i == s.lang, text: langs[i].name, flag: langs[i].flag, flags: tCenter, r: rc(x+half+px(4), yy, x+colW, yy+rowH)})
			continue
		}
		it = append(it, item{kind: kButton, id: "L" + strconv.Itoa(i), on: i == s.lang, text: langs[i].name, flag: langs[i].flag, flags: tCenter, r: rc(x, yy, x+colW, yy+rowH)})
	}
	rows := (to - from + 1) / 2
	return it, y + rows*(rowH+gap) + px(8)
}

// buildLangPage draws one of the language pages. Page 1 has Back + Next Page, middle pages have Previous Page + Next Page,
// the last page has Previous Page. Button widths are measured and shrunk if needed so nothing can overlap the title or each other.
func buildLangPage(s snapshot) ([]item, int) {
	pg := s.langPg
	var it []item
	W, pad := panelW(false), px(16)
	y, bh := px(14), px(28)
	leftID, leftText := "pgprev", tx("prevpage")
	if pg == 0 {
		leftID, leftText = "back", tx("back")
	}
	rightText := tx("nextpage")
	lw := max(px(64), textW(0, leftText)+px(24))
	rw := 0
	if pg < langPages-1 {
		rw = max(px(64), textW(0, rightText)+px(24))
	}
	if avail := W - 2*pad - px(110); lw+rw > avail {
		lw, rw = lw*avail/(lw+rw), rw*avail/(lw+rw)
	}
	it = append(it, item{kind: kButton, id: leftID, r: rc(pad, y, pad+lw, y+bh), text: leftText, flags: tCenter})
	if rw > 0 {
		it = append(it, item{kind: kButton, id: "pgnext", r: rc(W-pad-rw, y, W-pad, y+bh), text: rightText, flags: tCenter})
	}
	title := tx("languages") + "  " + strconv.Itoa(pg+1) + "/" + strconv.Itoa(langPages)
	it = append(it, item{kind: kText, r: rc(pad+lw+px(8), y, W-pad-rw-px(8), y+bh), text: title, font: 1, flags: tCenter})
	y += bh + px(14)
	// The last page is shorter (6 languages) and the final entry of langs is the EN US variant, so clamp the range.
	return langGrid(it, y, pg*langPerPage, min((pg+1)*langPerPage, len(langs)-1), s)
}

func rowItems(l, r, y int, name string, val int, id string) []item {
	return []item{
		{kind: kText, r: rc(l, y, r-px(40), y+px(20)), text: name, flags: tLeft},
		{kind: kText, r: rc(r-px(40), y, r, y+px(20)), text: strconv.Itoa(val), col: 1, flags: tRight},
		{kind: kSlider, id: id, r: rc(l, y+px(24), r, y+px(44))},
	}
}

// ---------------------------------------------------------------- painting

type palette struct {
	bg, surface, text, muted, accent, strong, track, btn, bgEnd, onText uint32
	fade                                                                bool
}

var (
	dark   = palette{0x16121f, 0x1f1930, 0xf1edfa, 0xa79dc2, 0xa78bfa, 0x8b5cf6, 0x3a3052, 0x2d2542, 0, 0xffffff, false}
	bright = palette{0xffffff, 0xf5f2fc, 0x1c1530, 0x6a5f87, 0x7c3aed, 0x6d28d9, 0xddd5f2, 0xe6e0f5, 0, 0xffffff, false}
)

func bgr(c uint32) uintptr { return uintptr((c&0xFF)<<16 | c&0xFF00 | (c>>16)&0xFF) }

type painter struct {
	g  uintptr
	br map[uint32]uintptr
}

func (p *painter) brush(c uint32) uintptr {
	if b, ok := p.br[c]; ok {
		return b
	}
	var b uintptr
	call(pGdipFill, uintptr(0xFF000000|c), ptr(&b))
	p.br[c] = b
	return b
}
func (p *painter) box(x, y, w, h int, c uint32) {
	call(pGdipRect, p.g, p.brush(c), iu(x), iu(y), iu(w), iu(h))
}
func (p *painter) dot(x, y, w, h int, c uint32) {
	call(pGdipEllipse, p.g, p.brush(c), iu(x), iu(y), iu(w), iu(h))
}
func (p *painter) round(x, y, w, h, r int, c uint32) {
	r = min(r, min(w, h)/2)
	p.box(x+r, y, w-2*r, h, c)
	p.box(x, y+r, w, h-2*r, c)
	p.dot(x, y, 2*r, 2*r, c)
	p.dot(x+w-2*r, y, 2*r, 2*r, c)
	p.dot(x, y+h-2*r, 2*r, 2*r, c)
	p.dot(x+w-2*r, y+h-2*r, 2*r, 2*r, c)
}
func (p *painter) star(r rect, c uint32) {
	cx, cy := float64(r.l+r.r)/2, float64(r.t+r.b)/2+0.5
	R := float64(r.r-r.l) / 2
	var pts [10]point
	for i := range pts {
		rad := R
		if i%2 == 1 {
			rad = R * 0.45
		}
		a := -math.Pi/2 + float64(i)*math.Pi/5
		pts[i] = point{int32(math.Round(cx + rad*math.Cos(a))), int32(math.Round(cy + rad*math.Sin(a)))}
	}
	call(pGdipPolygon, p.g, p.brush(c), uintptr(unsafe.Pointer(&pts[0])), 10, 0)
}

func sliderGeometry(r rect) (x0, x1, cy int) {
	tr := px(8)
	return int(r.l) + tr, int(r.r) - tr, int(r.t+r.b) / 2
}

func paint() {
	s := snap()
	items, h := build(s)
	w := panelW(s.help)
	pal := themePalettes[s.theme]
	var ps paintStruct
	hdc := call(pBeginPaint, hwnd, ptr(&ps))
	mem := call(pCompatDC, hdc)
	bmp := call(pCompatBmp, hdc, uintptr(w), uintptr(h))
	old := call(pSelect, mem, bmp)

	fillBackground(mem, pal, w, h)

	var g uintptr
	call(pGdipGraphics, mem, ptr(&g))
	call(pGdipSmooth, g, 4)
	p := &painter{g: g, br: map[uint32]uintptr{}}
	for _, it := range items {
		x, y, ww, hh := int(it.r.l), int(it.r.t), int(it.r.r-it.r.l), int(it.r.b-it.r.t)
		switch it.kind {
		case kCard:
			p.round(x, y, ww, hh, px(12), pal.surface)
		case kStar:
			if s.theme >= 2 {
				p.star(it.r, pal.accent)
			} else {
				call(pGdipInterp, p.g, 7)
				call(pGdipDrawImg, p.g, starImg, iu(x), iu(y), iu(ww), iu(hh))
			}
		case kButton:
			c := pal.btn
			if it.on {
				c = pal.strong
			}
			if (it.id == "mic" || it.id == "mute") && it.on {
				c = 0xED4245 // muted microphone: the whole button turns red, like Discord
			}
			rad := px(8)
			if ww < px(26) {
				rad = px(5)
			}
			p.round(x, y, ww, hh, rad, c)
			p.icon(it, pal, c)
			if it.flag != "" {
				p.flag(it)
			}
		case kBadge:
			p.icon(it, pal, pal.surface)
		case kCheck:
			if it.on {
				p.round(x, y, ww, hh, px(4), pal.strong)
				p.round(x+px(5), y+px(5), ww-px(10), hh-px(10), px(2), 0xffffff)
			} else {
				edge, inside := pal.muted, pal.bg
				if pal.fade {
					inside = gradientAt(pal, it.r, h)
					edge = readable(edge, inside)
				}
				p.round(x, y, ww, hh, px(4), edge)
				p.round(x+px(2), y+px(2), ww-px(4), hh-px(4), px(3), inside)
			}
		case kSlider:
			v := sliderValue(s, it.id)
			x0, x1, cy := sliderGeometry(it.r)
			th := px(6)
			cx := x0 + v*(x1-x0)/100
			fill := pal.strong
			if it.id == "v" && s.muted {
				fill = pal.muted
			}
			p.round(x0, cy-th/2, x1-x0, th, th/2, pal.track)
			p.round(x0, cy-th/2, cx-x0, th, th/2, fill)
			tr := px(8)
			p.dot(cx-tr, cy-tr, 2*tr, 2*tr, fill)
			p.dot(cx-tr+px(2), cy-tr+px(2), 2*tr-px(4), 2*tr-px(4), 0xffffff)
		}
		ring := pal.accent
		if pal.fade && it.kind != kSlider { // sliders are on a card
			ring = readable(ring, gradientAt(pal, it.r, h))
		}
		drawRing(p, it, ring)
	}
	call(pGdipDelGfx, g)
	for _, b := range p.br {
		call(pGdipDelBrush, b)
	}

	call(pBkMode, mem, 1)
	for _, it := range items {
		if it.text == "" {
			continue
		}
		col := pal.text
		switch it.col {
		case 1:
			col = pal.muted
		case 3:
			col = pal.accent
		case 4: // Claude orange, the color of the Claude logo
			col = 0xD97757
		case 5: // release line: fixed bright purple in every theme
			col = releaseColor
		}
		if it.kind == kButton && it.on {
			col = pal.onText
		}
		// The release line and the Claude name keep their fixed colors.
		if pal.fade && it.col != 4 && it.col != 5 && !onSurface(items, it.r) {
			col = readable(col, gradientAt(pal, it.r, h))
		}
		r := it.r
		if it.flag != "" {
			r.l += int32(px(30)) // leave room for the flag on the left
		}
		sp := u16(it.text)
		call(pSelect, mem, itemFont(it))
		call(pTextColor, mem, bgr(col))
		call(pDrawText, mem, uintptr(unsafe.Pointer(sp)), ^uintptr(0), ptr(&r), it.flags)
		runtime.KeepAlive(sp)
	}
	call(pBitBlt, hdc, 0, 0, uintptr(w), uintptr(h), mem, 0, 0, 0x00CC0020)
	call(pSelect, mem, old)
	call(pDeleteObj, bmp)
	call(pDeleteDC, mem)
	call(pEndPaint, hwnd, ptr(&ps))
}

func sliderValue(s snapshot, id string) int {
	if id == "v" {
		return s.vol
	}
	if i, err := strconv.Atoi(id[1:]); err == nil && i < len(s.disp) {
		return s.disp[i].val
	}
	return 0
}

// ---------------------------------------------------------------- input

func lparam(lp uintptr) (int, int) { return int(int16(lp & 0xFFFF)), int(int16((lp >> 16) & 0xFFFF)) }

func mouseDown(lp uintptr) {
	kbdFocus = false // a mouse click hides the keyboard focus ring
	x, y := lparam(lp)
	s := snap()
	items, _ := build(s)
	for _, it := range items {
		if it.kind != kSlider && it.kind != kButton && it.kind != kCheck && it.kind != kLink {
			continue
		}
		r := it.r
		if it.kind == kSlider {
			r.t -= int32(px(6))
			r.b += int32(px(4))
		}
		if it.kind == kCheck {
			r.r = it.hit
		}
		if x < int(r.l) || x >= int(r.r) || y < int(r.t) || y >= int(r.b) {
			continue
		}
		if it.kind == kSlider {
			drag = it.id
			call(pSetCapture, hwnd)
			setSlider(it, x)
			return
		}
		activate(it)
		return
	}
}

// activate runs the action of a button, check box or link. Mouse clicks and the keyboard (Enter, Space) both use it.
func activate(it item) {
	diagLog("INFO", "ui", "button %s", it.id)
	switch {
	case it.id == "quit":
		quit()
	case strings.HasPrefix(it.id, "ds"):
		if v, err := strconv.Atoi(it.id[2:]); err == nil {
			presetDisp = v // -1 = all displays
			relayout()
		}
	case it.id == "themes":
		mu.Lock()
		themesPage, help, langPage = true, false, false
		mu.Unlock()
		relayout()
	case it.id == "backthemes":
		mu.Lock()
		themesPage = false
		mu.Unlock()
		relayout()
	case len(it.id) == 2 && it.id[0] == 'T':
		setTheme(int(it.id[1] - '0'))
	case it.id == "mute":
		toggleSpeakerMute()
	case strings.HasPrefix(it.id, "pb") || strings.HasPrefix(it.id, "pv"):
		applyPreset(it.id)
	case it.id == "help" || it.id == "back":
		mu.Lock()
		help = it.id == "help"
		langPage, langPg, helpScroll = false, 0, 0
		themesPage = false
		mu.Unlock()
		relayout()
	case it.id == "langs":
		mu.Lock()
		langPage, help, langPg = true, false, 0
		mu.Unlock()
		relayout()
	case it.id == "pgnext" || it.id == "pgprev":
		mu.Lock()
		if it.id == "pgnext" && langPg < langPages-1 {
			langPg++
		} else if it.id == "pgprev" && langPg > 0 {
			langPg--
		}
		mu.Unlock()
		relayout()
	case len(it.id) > 1 && it.id[0] == 'L':
		selectLang(it.id)
	case it.id == "soundset":
		openURL("ms-settings:sound")
	case it.id == "snip":
		hidePanel()
		openURL("ms-screenclip:") // Windows screenshot overlay; no keys are sent
	case it.id == "mic":
		toggleMic()
	case it.id == "lock":
		lockPC()
	case it.id == "link":
		openURL(portfolioURL)
	case it.id == "linkclaude" || it.id == "claudeicon":
		openURL(claudeURL)
	case it.id == "ghicon":
		openURL(repoURL)
	case it.id == "night":
		toggleNight()
	case it.id == "awake":
		toggleAwake()
	case it.id == "off":
		screenOff()
	case it.id == "auto":
		mu.Lock()
		autostart = !autostart
		a := autostart
		mu.Unlock()
		go func() {
			defer guard()
			setAutostart(a)
		}()
	}
	call(pInvalidate, hwnd, 0, 0)
}

func mouseMove(lp uintptr) {
	x, _ := lparam(lp)
	items, _ := build(snap())
	for _, it := range items {
		if it.kind == kSlider && it.id == drag {
			setSlider(it, x)
			call(pInvalidate, hwnd, 0, 0)
		}
	}
}

func setSlider(it item, x int) {
	x0, x1, _ := sliderGeometry(it.r)
	setSliderValue(it, min(max((x-x0)*100/max(x1-x0, 1), 0), 100))
}

// setSliderValue sets a volume or display brightness slider to v (0-100).
func setSliderValue(it item, v int) {
	if it.id == "v" {
		mu.Lock()
		vol = v
		mu.Unlock()
		latest("v", v, setVolume)
		return
	}
	i, err := strconv.Atoi(it.id[1:])
	mu.Lock()
	if err != nil || i >= len(disp) {
		mu.Unlock()
		return
	}
	disp[i].val = v
	night = false
	mu.Unlock()
	latest(it.id, v, func(v int) { setBrightness(i, v) })
}

// ---------------------------------------------------------------- brightness

type physMon struct {
	h    uintptr
	desc [128]uint16
}
type monitor struct {
	h        uintptr
	name     string
	min, max uint32
}

var (
	dispMu sync.Mutex
	bufs   [][]physMon
	mons   []monitor
	hmons  []uintptr
	enumCB = syscall.NewCallback(func(hm, _, _, _ uintptr) uintptr { hmons = append(hmons, hm); return 1 })
)

func pct(m monitor) (int, bool) {
	var lo, cur, hi uint32
	if call(pGetBright, m.h, ptr(&lo), ptr(&cur), ptr(&hi)) == 0 || hi <= lo {
		return 0, false
	}
	return int((cur - lo) * 100 / (hi - lo)), true
}

func enumerateDisplays() {
	dispMu.Lock()
	for _, b := range bufs {
		call(pDestroyPhys, uintptr(len(b)), ptr(&b[0]))
	}
	bufs, mons, hmons = nil, nil, nil
	call(pEnumMonitors, 0, 0, enumCB, 0)
	for _, hm := range hmons {
		var n uint32
		if call(pNumPhys, hm, ptr(&n)) == 0 || n == 0 {
			continue
		}
		buf := make([]physMon, n)
		if call(pGetPhys, hm, uintptr(n), ptr(&buf[0])) == 0 {
			continue
		}
		bufs = append(bufs, buf)
		for _, pm := range buf {
			m := monitor{h: pm.h, name: syscall.UTF16ToString(pm.desc[:])}
			var lo, cur, hi uint32
			if call(pGetBright, pm.h, ptr(&lo), ptr(&cur), ptr(&hi)) != 0 && hi > lo {
				m.min, m.max = lo, hi
				mons = append(mons, m)
			}
		}
	}
	var list []dispState
	for i, m := range mons {
		v, _ := pct(m)
		name := m.name
		if name == "" {
			name = fmt.Sprintf("Display %d", i+1)
		}
		list = append(list, dispState{name: name, val: v, mon: i})
	}
	dispMu.Unlock()

	if v, ok := internalGet(); ok {
		list = append([]dispState{{name: "Built-in display", val: v, internal: true}}, list...)
	}
	mu.Lock()
	disp = list
	mu.Unlock()
}

func readValues() {
	mu.Lock()
	cur := append([]dispState(nil), disp...)
	mu.Unlock()
	for i, d := range cur {
		if d.internal {
			if v, ok := internalGet(); ok {
				cur[i].val = v
			}
			continue
		}
		dispMu.Lock()
		if d.mon < len(mons) {
			if v, ok := pct(mons[d.mon]); ok {
				cur[i].val = v
			}
		}
		dispMu.Unlock()
	}
	mu.Lock()
	if len(disp) == len(cur) {
		for i := range cur {
			disp[i].val = cur[i].val
		}
	}
	mu.Unlock()
}

func setBrightness(i, v int) {
	mu.Lock()
	if i >= len(disp) {
		mu.Unlock()
		return
	}
	d := disp[i]
	mu.Unlock()
	if d.internal {
		internalSet(v)
		return
	}
	dispMu.Lock()
	defer dispMu.Unlock()
	if d.mon < len(mons) {
		m := mons[d.mon]
		call(pSetBright, m.h, uintptr(m.min+uint32(v)*(m.max-m.min)/100))
	}
}

// ---------------------------------------------------------------- volume (Core Audio, raw COM)

var (
	clsidEnum = guid{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidEnum   = guid{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidEP     = guid{0x5CDF2C82, 0x841E, 0x4546, [8]byte{0x97, 0x22, 0x0C, 0xF7, 0x40, 0x78, 0x22, 0x9A}}
	audioCh   = make(chan func())
)

func audioLoop() {
	runtime.LockOSThread()
	call(pCoInit, 0, 0)
	for f := range audioCh {
		func() {
			defer guard()
			f()
		}()
	}
}

func audioDo(f func(ep uintptr)) { audioDoFlow(0, f) }

// audioErr holds the last endpoint error of each flow. Only the audio thread uses it.
var audioErr [2]uintptr

// audioRun runs job on the audio thread and waits for it. It must not be called from that thread.
func audioRun(job func()) {
	done := make(chan struct{})
	audioCh <- func() {
		defer close(done)
		job()
	}
	<-done
}

// audioDoFlow runs f on the default endpoint: flow 0 = speakers (render), 1 = microphone (capture).
func audioDoFlow(flow uintptr, f func(ep uintptr)) { audioRun(func() { withEndpoint(flow, 0, f) }) }

// withEndpoint opens the default endpoint of a flow and a role (0 = general use, 2 = communications) and runs
// f on it. It must run on the audio thread.
func withEndpoint(flow, role uintptr, f func(ep uintptr)) {
	var en, dev, ep uintptr
	if hr := call(pCoCreate, ptr(&clsidEnum), 0, 23, ptr(&iidEnum), ptr(&en)); int32(hr) < 0 {
		diagLog("ERROR", "audio", "CoCreateInstance failed: %s", hrText(hr))
		return
	}
	defer vcall(en, 2)
	if hr := vcall(en, 4, flow, role, ptr(&dev)); int32(hr) < 0 {
		if audioErr[flow] != hr { // logged once, not on every check of the microphone guard
			audioErr[flow] = hr
			diagLog("ERROR", "audio", "no default endpoint for flow %d: %s", flow, hrText(hr))
		}
		return
	}
	audioErr[flow] = 0
	defer vcall(dev, 2)
	if hr := vcall(dev, 3, ptr(&iidEP), 23, 0, ptr(&ep)); int32(hr) < 0 {
		diagLog("ERROR", "audio", "Activate(IAudioEndpointVolume) failed: %s", hrText(hr))
		return
	}
	defer vcall(ep, 2)
	f(ep)
}

func vcall(obj, idx uintptr, args ...uintptr) uintptr {
	// obj is the address of a COM object outside the Go heap. Its first field points to the table of methods.
	object := *(*unsafe.Pointer)(unsafe.Pointer(&obj))
	table := *(*unsafe.Pointer)(object)
	fn := *(*uintptr)(unsafe.Add(table, idx*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func getVolume() (v int, m bool) {
	audioDo(func(ep uintptr) {
		var f float32
		var mu int32
		vcall(ep, 9, ptr(&f))
		vcall(ep, 15, ptr(&mu))
		v, m = int(math.Round(float64(f)*100)), mu != 0
	})
	return
}

// toggleSpeakerMute reads the current mute state from the device, because another program may have changed it,
// and switches it. Muting the speakers also mutes the microphone.
func toggleSpeakerMute() {
	go func() {
		defer guard()
		audioDo(func(ep uintptr) {
			var cur int32
			if hr := vcall(ep, 15, ptr(&cur)); int32(hr) < 0 { // IAudioEndpointVolume::GetMute
				diagLog("ERROR", "audio", "GetMute failed: %s", hrText(hr))
				return
			}
			on := cur == 0
			if !setMuteOn(ep, on) {
				return
			}
			mu.Lock()
			muted = on
			mu.Unlock()
			if on {
				lockMic()
			}
		})
		refresh(false)
	}()
}

// setVolume sets the speaker level (0-100) with the device volume steps, which use integer COM calls only.
func setVolume(v int) {
	audioDo(func(ep uintptr) { setSpeakerPercent(ep, v) })
}

// ---------------------------------------------------------------- start-up

// Start-up entry: written straight to the registry with the Windows API, no child process.
const (
	runKeyPath      = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName    = "Lumistar"
	hkeyCurrentUser = uintptr(0x80000001)
	keyQueryValue   = uintptr(0x0001)
	keySetValue     = uintptr(0x0002)
	regSZ           = uintptr(1)
)

var (
	pRegCreate = advapi32.NewProc("RegCreateKeyExW")
	pRegOpen   = advapi32.NewProc("RegOpenKeyExW")
	pRegSet    = advapi32.NewProc("RegSetValueExW")
	pRegQuery  = advapi32.NewProc("RegQueryValueExW")
	pRegDelete = advapi32.NewProc("RegDeleteValueW")
	pRegClose  = advapi32.NewProc("RegCloseKey")
)

// regOK reports ERROR_SUCCESS. Only the low 32 bits of a registry call's result are meaningful.
func regOK(r uintptr) bool { return int32(r) == 0 }

// autostartOn reports whether "Launch at startup" is set.
func autostartOn() bool { return autostartCommand() != "" }

// autostartCommand returns the command of the "Launch at startup" entry, or "" when there is none.
func autostartCommand() string {
	keyPath, name := u16(runKeyPath), u16(runValueName)
	defer runtime.KeepAlive(keyPath)
	defer runtime.KeepAlive(name)
	var hk uintptr
	if !regOK(call(pRegOpen, hkeyCurrentUser, uintptr(unsafe.Pointer(keyPath)), 0, keyQueryValue, ptr(&hk))) {
		return ""
	}
	defer call(pRegClose, hk)
	var buf [1024]uint16
	size := uint32(len(buf) * 2)
	if !regOK(call(pRegQuery, hk, uintptr(unsafe.Pointer(name)), 0, 0, uintptr(unsafe.Pointer(&buf[0])), ptr(&size))) {
		return ""
	}
	return syscall.UTF16ToString(buf[:])
}

// repairAutostart points "Launch at startup" at this program when the file it names no longer exists, for
// example after Lumistar.exe was moved.
func repairAutostart() {
	path := strings.Trim(autostartCommand(), `"`)
	if path == "" {
		return
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		setAutostart(true)
		diagLog("INFO", "autostart", "the startup entry pointed to a missing file; it now points to this program")
	}
}

func setAutostart(on bool) {
	keyPath, name := u16(runKeyPath), u16(runValueName)
	var hk uintptr
	defer runtime.KeepAlive(keyPath)
	defer runtime.KeepAlive(name)
	if !on {
		if regOK(call(pRegOpen, hkeyCurrentUser, uintptr(unsafe.Pointer(keyPath)), 0, keySetValue, ptr(&hk))) {
			call(pRegDelete, hk, uintptr(unsafe.Pointer(name)))
			call(pRegClose, hk)
		}
		return
	}
	exe, _ := os.Executable()
	data := utf16z(`"` + exe + `"`)
	if regOK(call(pRegCreate, hkeyCurrentUser, uintptr(unsafe.Pointer(keyPath)), 0, 0, 0, keySetValue, 0, ptr(&hk), 0)) {
		call(pRegSet, hk, uintptr(unsafe.Pointer(name)), 0, regSZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
		call(pRegClose, hk)
	}
	runtime.KeepAlive(data)
}

// ---------------------------------------------------------------- extras

var pExecState = kernel32.NewProc("SetThreadExecutionState")

// Night: dims every display to a low level; press again to restore the previous levels.
func toggleNight() {
	mu.Lock()
	n := len(disp)
	if !night {
		nightSaved = make([]int, n)
		for i := range disp {
			nightSaved[i], disp[i].val = disp[i].val, nightLevel
		}
	} else if len(nightSaved) == n {
		for i := range disp {
			disp[i].val = nightSaved[i]
		}
	}
	night = !night
	vals := make([]int, n)
	for i := range disp {
		vals[i] = disp[i].val
	}
	mu.Unlock()
	for i, v := range vals {
		latest("b"+strconv.Itoa(i), v, func(x int) { setBrightness(i, x) })
	}
}

// restoreNight puts the saved levels back when the program exits while Night is on.
func restoreNight() {
	mu.Lock()
	var levels []int
	if night && len(nightSaved) == len(disp) {
		levels = append(levels, nightSaved...)
	}
	night = false
	mu.Unlock()
	for i, v := range levels {
		setBrightness(i, v)
	}
}

// Stay awake: stops the PC and screens from sleeping until switched off or Lumistar quits.
func toggleAwake() {
	mu.Lock()
	awake = !awake
	a := awake
	mu.Unlock()
	flags := uintptr(0x80000000) // ES_CONTINUOUS
	if a {
		flags |= 0x3 // ES_SYSTEM_REQUIRED | ES_DISPLAY_REQUIRED
	}
	call(pExecState, flags)
}

// Screen off: switches the monitors off; move the mouse to wake them.
func screenOff() {
	hidePanel()
	go func() {
		time.Sleep(500 * time.Millisecond)
		call(pPostMessage, 0xFFFF, 0x112, 0xF170, 2)
	}()
}

// ---------------------------------------------------------------- help page, star artwork, link

//go:embed star.raw
var starRaw []byte

var (
	starImg      uintptr
	pGetDC       = user32.NewProc("GetDC")
	pReleaseDC   = user32.NewProc("ReleaseDC")
	pTextExt     = gdi32.NewProc("GetTextExtentPoint32W")
	pShellExec   = shell32.NewProc("ShellExecuteW")
	pGdipBitmap  = gdiplus.NewProc("GdipCreateBitmapFromScan0")
	pGdipDrawImg = gdiplus.NewProc("GdipDrawImageRectI")
	pGdipInterp  = gdiplus.NewProc("GdipSetInterpolationMode")
	measureCache = map[string]int{}
)

const portfolioURL = "https://guns.lol/fuwifur"

func panelW(help bool) int {
	if help {
		return px(520)
	}
	return px(400)
}

func relayout() {
	st := snap()
	_, h := build(st)
	w := panelW(st.help)
	x := max(curX+curW-w, 8)
	y := max(curY+curH-h, 8)
	if x != curX || y != curY || w != curW || h != curH {
		call(pSetWindowPos, hwnd, 0, iu(x), iu(y), uintptr(w), iu(h), 0x14)
		curX, curY, curW, curH = x, y, w, h
	}
	call(pInvalidate, hwnd, 0, 0)
	call(pUpdateWindow, hwnd) // paint at once, so a new size never shows unpainted edges
}

func openURL(u string) {
	verb, url := u16("open"), u16(u)
	call(pShellExec, 0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(url)), 0, 0, 1)
	runtime.KeepAlive(verb)
	runtime.KeepAlive(url)
}

// measure returns the wrapped height of text in the given font and width.
func measure(font int, s string, w int) int {
	key := fmt.Sprintf("%d|%d|%s", font, w, s)
	if v, ok := measureCache[key]; ok {
		return v
	}
	dc := call(pGetDC, 0)
	old := call(pSelect, dc, fonts[font])
	r := rect{0, 0, int32(w), 0}
	sp := u16(s)
	call(pDrawText, dc, uintptr(unsafe.Pointer(sp)), ^uintptr(0), ptr(&r), 0x10|0x800|0x400)
	runtime.KeepAlive(sp)
	call(pSelect, dc, old)
	call(pReleaseDC, 0, dc)
	measureCache[key] = int(r.b)
	return int(r.b)
}

// textW returns the exact single-line width of text (trailing spaces included).
func textW(font int, s string) int { return textWHandle(fonts[font], s) }

var textWCache = map[string]int{}

// textWHandle is textW for a font handle.
func textWHandle(font uintptr, s string) int {
	key := strconv.FormatUint(uint64(font), 16) + "|" + s
	if v, ok := textWCache[key]; ok {
		return v
	}
	dc := call(pGetDC, 0)
	old := call(pSelect, dc, font)
	u := utf16z(s)
	var sz [2]int32
	call(pTextExt, dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), ptr(&sz))
	runtime.KeepAlive(u)
	call(pSelect, dc, old)
	call(pReleaseDC, 0, dc)
	textWCache[key] = int(sz[0])
	return int(sz[0])
}

func buildHelp() ([]item, int) {
	var it []item
	W, pad, ip := panelW(true), px(16), px(14)
	y, bh := px(14), px(28)
	bw := max(px(64), textW(0, tx("back"))+px(24))
	it = append(it, item{kind: kButton, id: "back", r: rc(pad, y, pad+bw, y+bh), text: tx("back"), flags: tCenter})
	it = append(it, item{kind: kText, r: rc(pad+bw+px(12), y, W-pad, y+bh), text: tx("helptitle"), font: 1, flags: tLeft})
	y += bh + px(12)

	intro := tx("intro")
	ih := measure(3, intro, W-2*pad)
	it = append(it, item{kind: kText, r: rc(pad, y, W-pad, y+ih), text: intro, font: 3, col: 1, flags: tWrap})
	y += ih + px(12)

	ic := func(n int) string { return "\x01" + string(rune('0'+n)) } // a row whose name is a picture
	rows := [][2]string{
		{tx("brightness"), tx("d_brightness")},
		{tx("volume"), tx("d_volume")},
		{ic(6), tx("d_mute")},
		{ic(1), tx("d_mic")},
		{tx("night"), tx("d_night")},
		{tx("awake"), tx("d_awake")},
		{tx("screenoff"), tx("d_screenoff")},
		{tx("themes"), tx("d_theme")},
		{tx("launch"), tx("d_launch")},
		{tx("lock"), tx("d_lock")},
		{tx("languages"), tx("d_languages")},
		{ic(11), tx("d_snip")},
		{ic(7), tx("d_sound")},
		{tx("quit"), tx("d_quit")},
	}
	nameW := px(112)
	descW := W - 2*pad - 2*ip - nameW - px(10)
	hs := make([]int, len(rows))
	total := 0
	for i, r := range rows {
		nh := measure(2, r[0], nameW)
		if strings.HasPrefix(r[0], "\x01") {
			nh = px(22)
		}
		hs[i] = max(nh, measure(3, r[1], descW))
		total += hs[i] + px(8)
	}
	ch := px(12) + total + px(2)
	it = append(it, item{kind: kCard, r: rc(pad, y, W-pad, y+ch)})
	ry := y + px(12)
	for i, r := range rows {
		if strings.HasPrefix(r[0], "\x01") {
			it = append(it, item{kind: kBadge, icon: int(r[0][1] - '0'), r: rc(pad+ip, ry, pad+ip+px(30), ry+px(22))})
		} else {
			it = append(it, item{kind: kText, r: rc(pad+ip, ry, pad+ip+nameW, ry+hs[i]), text: r[0], font: 2, col: 3, flags: tWrap})
		}
		it = append(it, item{kind: kText, r: rc(pad+ip+nameW+px(10), ry, W-pad-ip, ry+hs[i]), text: r[1], font: 3, flags: tWrap})
		ry += hs[i] + px(8)
	}
	y += ch + px(14)

	// Credits: [GitHub logo]  Credits: Made by fuwifur using Claude Sonnet 5.6 and Haiku 5.5  [Claude logo]
	// "fuwifur" opens the portfolio, "Claude" and the Claude logo open claude.ai, the GitHub logo opens the repository.
	p1, p2, p3, p4, p5 := "Credits: Made by ", "fuwifur", " using ", "Claude", " Sonnet 5.6 and Haiku 5.5"
	w1, w2, w3, w4, w5 := textW(3, p1), textW(2, p2), textW(3, p3), textW(2, p4), textW(3, p5)
	isz, igap, lh := px(26), px(10), px(18)
	x := (W - (isz + igap + w1 + w2 + w3 + w4 + w5 + igap + isz)) / 2
	iy := y + lh/2 - isz/2
	it = append(it, item{kind: kButton, id: "ghicon", icon: 2, r: rc(x, iy, x+isz, iy+isz)})
	x += isz + igap
	it = append(it, item{kind: kText, r: rc(x, y, x+w1+px(2), y+lh), text: p1, font: 3, col: 1, flags: tLeft})
	x += w1
	it = append(it, item{kind: kLink, id: "link", r: rc(x, y, x+w2+px(2), y+lh), text: p2, font: 2, col: 3, flags: tLeft})
	x += w2
	it = append(it, item{kind: kText, r: rc(x, y, x+w3+px(2), y+lh), text: p3, font: 3, col: 1, flags: tLeft})
	x += w3
	it = append(it, item{kind: kLink, id: "linkclaude", r: rc(x, y, x+w4+px(2), y+lh), text: p4, font: 2, col: 4, flags: tLeft})
	x += w4
	it = append(it, item{kind: kText, r: rc(x, y, x+w5+px(2), y+lh), text: p5, font: 3, col: 1, flags: tLeft})
	x += w5 + igap
	it = append(it, item{kind: kButton, id: "claudeicon", icon: 3, r: rc(x, iy, x+isz, iy+isz)})
	y += isz + px(8)
	it = append(it, item{kind: kButton, id: "link", r: rc(pad, y, W-pad, y+bh), text: "Open guns.lol/fuwifur", flags: tCenter})
	pageH := y + bh + px(16)
	if workH > 0 && pageH > workH { // taller than the screen: scroll with the mouse wheel
		helpScroll = min(max(helpScroll, 0), pageH-workH)
		for i := range it {
			it[i].r.t -= int32(helpScroll)
			it[i].r.b -= int32(helpScroll)
		}
		return it, workH
	}
	helpScroll = 0
	return it, pageH
}

// ---------------------------------------------------------------- presets

func presetItems(prefix string, right, y int, active func(int) bool) []item {
	size, gap := px(24), px(2)
	x := right - (10*size + 9*gap)
	var out []item
	for i := 1; i <= 10; i++ {
		v := i * 10
		out = append(out, item{kind: kButton, id: prefix + strconv.Itoa(v), font: 4, on: active(v), text: strconv.Itoa(v),
			r: rc(x, y, x+size, y+size), flags: tCenter})
		x += size + gap
	}
	return out
}

func applyPreset(id string) {
	v, err := strconv.Atoi(id[2:])
	if err != nil {
		return
	}
	if id[:2] == "pv" {
		mu.Lock()
		vol = v
		mu.Unlock()
		latest("v", v, setVolume)
		return
	}
	var targets []int
	mu.Lock()
	for i := range disp {
		if presetDisp < 0 || presetDisp == i {
			disp[i].val = v
			targets = append(targets, i)
		}
	}
	night = false
	mu.Unlock()
	for _, i := range targets {
		latest("b"+strconv.Itoa(i), v, func(x int) { setBrightness(i, x) })
	}
}

// ---------------------------------------------------------------- languages and translations

type language struct{ code, name, flag string }

// 96 languages in 6 pages of 16. Page 1: European languages (EN US | EN UK share one cell). Page 2: the most spoken
// Turkic languages, excluding Turkish and Azerbaijani. Pages 3-4: Persian, Kurdish, Greek and Caucasian languages, then
// the most spoken remaining languages. Pages 5-6: the most spoken remaining languages. The last entry is EN US.
var langs = []language{
	{"en", "EN UK", "gb"},
	{"de", "Deutsch", "de"},
	{"tr", "Türkçe", "tr"},
	{"az", "Azərbaycanca", "az"},
	{"es", "Español", "es"},
	{"fr", "Français", "fr"},
	{"pl", "Polski", "pl"},
	{"ru", "Русский", "ru"},
	{"pt", "Português", "pt"},
	{"it", "Italiano", "it"},
	{"nl", "Nederlands", "nl"},
	{"ro", "Română", "ro"},
	{"hu", "Magyar", "hu"},
	{"sv", "Svenska", "se"},
	{"cs", "Čeština", "cz"},
	{"ca", "Català", "es-ct"},
	{"uz", "Oʻzbekcha", "uz"},
	{"kk", "Қазақша", "kz"},
	{"ug", "ئۇيغۇرچە", "cn"},
	{"tk", "Türkmençe", "tm"},
	{"ky", "Кыргызча", "kg"},
	{"tt", "Татарча", "ru"},
	{"ba", "Башҡортса", "ru"},
	{"cv", "Чӑвашла", "ru"},
	{"qxq", "قشقایی", "ir"},
	{"kaa", "Qaraqalpaqsha", "uz"},
	{"crh", "Qırımtatarca", "ua"},
	{"kum", "Къумукъ", "ru"},
	{"sah", "Саха тыла", "ru"},
	{"krc", "Къарачай-Малкъар", "ru"},
	{"tyv", "Тыва дыл", "ru"},
	{"gag", "Gagauzça", "md"},
	{"fa", "فارسی", "ir"},
	{"ku", "Kurdî", "iq"},
	{"el", "Ελληνικά", "gr"},
	{"prs", "دری", "af"},
	{"tg", "Тоҷикӣ", "tj"},
	{"hy", "Հայերեն", "am"},
	{"ckb", "کوردی", "iq"},
	{"ka", "ქართული", "ge"},
	{"zza", "Zazaki", "tr"},
	{"ce", "Нохчийн", "ru"},
	{"av", "Авар мацӀ", "ru"},
	{"lez", "Лезги чӀал", "ru"},
	{"os", "Ирон", "ru"},
	{"kbd", "Адыгабзэ", "ru"},
	{"ady", "Адыгэбзэ", "ru"},
	{"inh", "ГӀалгӀай мотт", "ru"},
	{"ab", "Аҧсуа бызшәа", "ge"},
	{"zh", "中文", "cn"},
	{"hi", "हिन्दी", "in"},
	{"ar", "العربية", "sa"},
	{"bn", "বাংলা", "bd"},
	{"ur", "اردو", "pk"},
	{"id", "Bahasa Indonesia", "id"},
	{"sw", "Kiswahili", "tz"},
	{"ja", "日本語", "jp"},
	{"pa", "ਪੰਜਾਬੀ", "in"},
	{"mr", "मराठी", "in"},
	{"te", "తెలుగు", "in"},
	{"vi", "Tiếng Việt", "vn"},
	{"jv", "Basa Jawa", "id"},
	{"ms", "Bahasa Melayu", "my"},
	{"fil", "Filipino", "ph"},
	{"ko", "한국어", "kr"},
	{"ta", "தமிழ்", "in"},
	{"ha", "Hausa", "ng"},
	{"gu", "ગુજરાતી", "in"},
	{"th", "ไทย", "th"},
	{"kn", "ಕನ್ನಡ", "in"},
	{"ps", "پښتو", "af"},
	{"am", "አማርኛ", "et"},
	{"bho", "भोजपुरी", "in"},
	{"yo", "Yorùbá", "ng"},
	{"my", "မြန်မာ", "mm"},
	{"su", "Basa Sunda", "id"},
	{"uk", "Українська", "ua"},
	{"or", "ଓଡ଼ିଆ", "in"},
	{"ml", "മലയാളം", "in"},
	{"om", "Afaan Oromoo", "et"},
	{"mai", "मैथिली", "in"},
	{"ne", "नेपाली", "np"},
	{"ig", "Igbo", "ng"},
	{"sd", "سنڌي", "pk"},
	{"ceb", "Cebuano", "ph"},
	{"zu", "isiZulu", "za"},
	{"mg", "Malagasy", "mg"},
	{"so", "Soomaali", "so"},
	{"xh", "isiXhosa", "za"},
	{"af", "Afrikaans", "za"},
	{"si", "සිංහල", "lk"},
	{"km", "ខ្មែរ", "kh"},
	{"he", "עברית", "il"},
	{"bg", "Български", "bg"},
	{"sr", "Српски", "rs"},
	{"da", "Dansk", "dk"},
	{"enus", "EN US", "us"},
}

// enUSIndex is the EN US entry (the last one). US English is the default language.
var enUSIndex = len(langs) - 1
var lang = enUSIndex

// tx returns the panel text for key in the chosen language (English when a translation is missing).
// russianFallback lists the minority languages of Russia and the Caucasus that have no reliable
// translation yet. Where their text is missing, Russian is shown instead of English.
var russianFallback = map[string]bool{
	"ab": true, "av": true, "ce": true, "lez": true, "os": true, "kbd": true, "ady": true, "inh": true,
	"tt": true, "ba": true, "cv": true, "sah": true, "tyv": true, "krc": true, "kum": true,
}

func langIndexOf(code string) int {
	for i, l := range langs {
		if l.code == code {
			return i
		}
	}
	return -1
}

var ruCol = langIndexOf("ru")

func tx(key string) string {
	v := strs[key]
	if lang >= 0 && lang < len(v) && v[lang] != "" {
		return v[lang]
	}
	if lang >= 0 && lang < len(langs) && russianFallback[langs[lang].code] && ruCol >= 0 && ruCol < len(v) && v[ruCol] != "" {
		return v[ruCol]
	}
	return v[0]
}

// Column order follows langs above (the last column is EN US). An empty entry means "not translated yet": tx falls back to Russian for the languages in russianFallback, otherwise to English.
var strs = map[string][97]string{
	"brightness":   {"Brightness", "Helligkeit", "Parlaklık", "Parlaqlıq", "Brillo", "Luminosité", "Jasność", "Яркость", "Brilho", "Luminosità", "Helderheid", "Luminozitate", "Fényerő", "Ljusstyrka", "Jas", "Brillantor", "Yorqinlik", "Жарықтық", "يورۇقلۇق", "Ýagtylyk", "Жарыктык", "Яктылык", "Яҡтылыҡ", "Ҫутлӑх", "روشنایی", "Jarqıraw", "Parlaqlıq", "Ярықлыҕы", "", "Жарыкълыкъ", "", "Parlaklık", "روشنایی", "Ronahî", "Φωτεινότητα", "روشنی", "Равшанӣ", "Պայծառություն", "ڕووناکی", "სიკაშკაშე", "Ronahî", "", "", "", "", "", "", "", "", "亮度", "चमक", "السطوع", "উজ্জ্বলতা", "روشنی", "Kecerahan", "Mwangaza", "明るさ", "ਚਮਕ", "चमक", "ప్రకాశం", "Độ sáng", "Padhang", "Kecerahan", "Liwanag", "밝기", "பிரகாசம்", "Haske", "તેજ", "ความสว่าง", "ಹೊಳಪು", "روښنایی", "ብሩህነት", "", "Ìmọ́lẹ̀", "တောက်ပမှု", "", "Яскравість", "", "തെളിച്ചം", "", "", "चमक", "Ìhè", "", "", "Ukukhanya", "", "Iftiin", "Ukukhanya", "Helderheid", "දීප්තිය", "ពន្លឺ", "בהירות", "Яркост", "Осветљеност", "Lysstyrke", ""},
	"alldisp":      {"All"},
	"volume":       {"Volume", "Lautstärke", "Ses", "Səs", "Volumen", "Volume", "Głośność", "Громкость", "Volume", "Volume", "Volume", "Volum", "Hangerő", "Volym", "Hlasitost", "Volum", "Ovoz balandligi", "Дыбыс деңгейі", "ئاۋاز", "Ses derejesi", "Үн деңгээли", "Тавыш көче", "Тауыш", "Сас", "صدا", "Dawıs", "Ses", "Ses", "", "Ses", "", "Ses", "بلندی صدا", "Deng", "Ένταση", "صدا", "Баландии садо", "Ձայնի ուժգնություն", "دەنگ", "ხმის სიძლიერე", "Deng", "", "", "", "", "", "", "", "", "音量", "आवाज़", "مستوى الصوت", "ভলিউম", "آواز", "Volume", "Sauti", "音量", "ਆਵਾਜ਼", "आवाज", "వాల్యూమ్", "Âm lượng", "Volume", "Kelantangan", "Lakas ng tunog", "볼륨", "ஒலியளவு", "Ƙarar sauti", "વોલ્યુમ", "ระดับเสียง", "ವಾಲ್ಯೂಮ್", "غږ", "ድምፅ", "", "Ohùn", "အသံ", "", "Гучність", "", "ശബ്ദം", "", "", "आवाज", "Mgbapụta ụda", "", "", "Ivolumu", "", "Cod", "Ivolumu", "Volume", "හඬ පරිමාව", "កម្រិតសំឡេង", "עוצמת קול", "Сила на звука", "Јачина звука", "Lydstyrke", ""},
	"speakers":     {"Speakers", "Lautsprecher", "Hoparlörler", "Dinamiklər", "Altavoces", "Haut-parleurs", "Głośniki", "Динамики", "Alto-falantes", "Altoparlanti", "Luidsprekers", "Difuzoare", "Hangszórók", "Högtalare", "Reproduktory", "Altaveus", "Karnaylar", "Динамиктер", "ئاۋازلىقلار", "Dinamikler", "Динамиктер", "Динамиклар", "Динамиктар", "Динамиксем", "بلندگوها", "Dinamikler", "Dinamikler", "Динамиклер", "", "Динамиклер", "", "Dinamikler", "بلندگوها", "Dengdêr", "Ηχεία", "بلندگوها", "Баландгӯякҳо", "Բարձրախոսներ", "بەرزکەرەوەکان", "დინამიკები", "Dengdêr", "", "", "", "", "", "", "", "", "扬声器", "स्पीकर", "مكبرات الصوت", "স্পিকার", "اسپیکر", "Speaker", "Vipaza sauti", "スピーカー", "ਸਪੀਕਰ", "स्पीकर्स", "స్పీకర్లు", "Loa", "Speaker", "Pembesar suara", "Mga speaker", "스피커", "ஸ்பீக்கர்கள்", "Lasifika", "સ્પીકર્સ", "ลำโพง", "ಸ್ಪೀಕರ್‌ಗಳು", "لوډ سپیکرونه", "ድምጽ ማጉያዎች", "", "Àwọn agbóhùnsáfẹ́fẹ́", "စပီကာများ", "", "Динаміки", "", "സ്പീക്കറുകൾ", "", "", "स्पिकरहरू", "Ndị na-ekwu okwu", "", "", "Izipikha", "", "Sameecado", "Izithethi", "Luidsprekers", "විකාශක", "ឧបករណ៍បំពង្រីកសំឡេង", "רמקולים", "Колонки", "Звучници", "Højttalere", ""},
	"mute":         {"Mute", "Stumm", "Sessiz", "Səssiz", "Silenciar", "Muet", "Wycisz", "Без звука", "Silenciar", "Muto", "Dempen", "Dezactivează sunetul", "Némítás", "Ljud av", "Ztlumit", "Silencia", "Ovozsiz", "Дыбысты өшіру", "ئاۋازنى ئۆچۈر", "Sessiz", "Үндү өчүрүү", "Тавышны сүндерү", "Тауышты һүндерергә", "Сасине ҫаратасси", "بی‌صدا", "Dawıstı óshiriw", "Sesni qapat", "Sesni öshürüw", "", "Сесни өчюрюү", "", "Sesi kapat", "بی‌صدا", "Bêdeng bike", "Σίγαση", "بی‌صدا", "Хомӯш кардани садо", "Անջատել ձայնը", "بێدەنگ", "დადუმება", "Deng bi bêdeng", "", "", "", "", "", "", "", "", "静音", "म्यूट", "كتم", "মিউট", "خاموش", "Bisukan", "Nyamazisha", "ミュート", "ਮਿਊਟ", "म्यूट", "మ్యూట్", "Tắt tiếng", "Bisu", "Senyap", "I-mute", "음소거", "ஒலியடக்கு", "Rufe sauti", "મ્યૂટ", "ปิดเสียง", "ಮ್ಯೂಟ್", "غږ بند کړئ", "ድምጽ አጥፋ", "", "Pa ohùn mọ́lẹ̀", "အသံတိတ်", "", "Вимкнути звук", "", "നിശബ്ദമാക്കുക", "", "", "म्युट", "Mechie ụda", "", "", "Thulisa", "", "Aamusi", "Thulisa", "Demp", "නිහඬ කරන්න", "បិទសំឡេង", "השתק", "Заглушаване", "Искључи звук", "Slå lyd fra", ""},
	"night":        {"Night", "Nacht", "Gece", "Gecə", "Noche", "Nuit", "Noc", "Ночь", "Noite", "Notte", "Nacht", "Noapte", "Éjszaka", "Natt", "Noc", "Nit", "Tun", "Түн", "كېچە", "Gije", "Түн", "Төн", "Төн", "Ир", "شب", "Tún", "Gece", "Tün", "", "Тюн", "", "Gece", "شب", "Şev", "Νύχτα", "شب", "Шаб", "Գիշեր", "شەو", "ღამე", "Şew", "", "", "", "", "", "", "", "", "夜间", "रात", "ليل", "রাত", "رات", "Malam", "Usiku", "夜間", "ਰਾਤ", "रात्र", "రాత్రి", "Ban đêm", "Wengi", "Malam", "Gabi", "야간", "இரவு", "Dare", "રાત", "กลางคืน", "ರಾತ್ರಿ", "شپه", "ሌሊት", "", "Òru", "ညဘက်", "", "Ніч", "", "രാത്രി", "", "", "रात", "Abalị", "", "", "Ubusuku", "", "Habeen", "Ubusuku", "Nag", "රාත්‍රිය", "ពេលយប់", "לילה", "Нощ", "Ноћ", "Nat", ""},
	"light":        {"Light", "Hell", "Açık", "Açıq", "Claro", "Clair", "Jasny", "Светлая", "Claro", "Chiaro", "Licht", "Luminos", "Világos", "Ljust", "Světlý", "Clar", "Och", "Ашық", "يورۇق", "Açyk", "Жарык", "Ачык", "Яҡты", "Ҫутӑ", "روشن", "Jaqtı", "Açıq", "Ashıq", "", "Ачыкъ", "", "Açık", "روشن", "Ronak", "Φωτεινό", "روشن", "Равшан", "Բաց", "ڕووناک", "ღია", "Ronak", "", "", "", "", "", "", "", "", "浅色", "हल्का", "فاتح", "হালকা", "روشن", "Terang", "Mwanga", "ライト", "ਲਾਈਟ", "लाइट", "లైట్", "Sáng", "Cerah", "Cerah", "Maliwanag", "라이트", "ஒளி", "Mai haske", "હળવું", "สว่าง", "ಲೈಟ್", "روښانه", "ብሩህ", "", "Ìmọ́lẹ̀", "အလင်း", "", "Світла", "", "ലൈറ്റ്", "", "", "उज्यालो", "Ọcha", "", "", "Okukhanyayo", "", "Iftiin", "Okukhanyayo", "Lig", "ආලෝක", "ភ្លឺ", "בהיר", "Светла", "Светла", "Lyst", ""},
	"quit":         {"Quit", "Beenden", "Çık", "Çıx", "Salir", "Quitter", "Zamknij", "Выход", "Sair", "Esci", "Afsluiten", "Ieșire", "Kilépés", "Avsluta", "Ukončit", "Surt", "Chiqish", "Шығу", "چىق", "Çyk", "Чыгуу", "Чыгу", "Сығыу", "Тухасси", "خروج", "Shıǵıw", "Çıq", "Shıǵıw", "", "Чыгъыу", "", "Çık", "خروج", "Derkeve", "Έξοδος", "خروج", "Баромад", "Ելք", "دەرچوون", "გამოსვლა", "Derkeve", "", "", "", "", "", "", "", "", "退出", "बंद करें", "خروج", "বন্ধ", "بند کریں", "Keluar", "Toka", "終了", "ਬਾਹਰ ਨਿਕਲੋ", "बंद करा", "నిష్క్రమించు", "Thoát", "Metu", "Keluar", "Lumabas", "종료", "வெளியேறு", "Fita", "બહાર નીકળો", "ออก", "ನಿರ್ಗಮಿಸಿ", "وتل", "ውጣ", "", "Jáde", "ထွက်မည်", "", "Вихід", "", "പുറത്തുകടക്കുക", "", "", "बाहिर निस्कनुहोस्", "Pụọ", "", "", "Phuma", "", "Ka bax", "Phuma", "Verlaat", "ඉවත් වන්න", "ចេញ", "יציאה", "Изход", "Изађи", "Afslut", ""},
	"awake":        {"Stay awake", "Wach halten", "Uyanık tut", "Oyaq saxla", "Mantener activo", "Rester actif", "Nie usypiaj", "Не засыпать", "Manter ativo", "Mantieni attivo", "Wakker houden", "Menține activ", "Ébren tartás", "Håll vaken", "Udržet vzhůru", "Mantén actiu", "Uyg‘oq saqlash", "Ояу ұстау", "ئويغاق تۇت", "Oýaw saklamak", "Ойгоо кармоо", "Уяу тоту", "Уянып торорға", "Вӑранса тăрасси", "بیدار نگه‌دار", "Oyaw ústaw", "Uyanıq tut", "Oyaw", "", "Ойгъаракъ тутуу", "", "Uyanık dur", "بیدار نگه‌دار", "Hişyar bihêle", "Μόνιμη ενεργοποίηση", "بیدار نگه داشتن", "Бедор нигоҳ доштан", "Արթուն պահել", "بە بیدارەوە بهێڵەرەوە", "ეკრანის ჩართულად დატოვება", "Hişyar bımane", "", "", "", "", "", "", "", "", "保持唤醒", "जागृत रखें", "إبقاء مستيقظاً", "জাগিয়ে রাখুন", "جاگتے رکھیں", "Tetap aktif", "Baki macho", "スリープ防止", "ਜਾਗਦੇ ਰੱਖੋ", "जागे ठेवा", "మేల్కొని ఉంచు", "Luôn bật", "Tetep melek", "Kekal berjaga", "Manatiling gising", "화면 켜짐 유지", "விழித்திருக்கவும்", "Ci gaba da farke", "જાગતા રાખો", "ไม่ให้หลับ", "ಎಚ್ಚರವಾಗಿಡಿ", "ویښ وساتئ", "ንቁ አድርግ", "", "Jẹ́ kó wà lójúfò", "နိုးကြားနေမည်", "", "Не засинати", "", "ഉണർന്നിരിക്കുക", "", "", "जागा राख्नुहोस्", "Debe ya na-arụ ọrụ", "", "", "Hlala uvukile", "", "Ha seexan", "Hlala uphapheme", "Hou wakker", "අවදියෙන් තබන්න", "រក្សាឱ្យភ្ញាក់", "שמור ערות", "Остани буден", "Остани будан", "Hold vågen", ""},
	"screenoff":    {"Screen off", "Bildschirm aus", "Ekranı kapat", "Ekranı söndür", "Apagar pantalla", "Éteindre l'écran", "Wyłącz ekran", "Выкл. экран", "Desligar tela", "Spegni schermo", "Scherm uit", "Oprește ecranul", "Képernyő ki", "Skärm av", "Vypnout obrazovku", "Apaga la pantalla", "Ekranni o‘chirish", "Экранды өшіру", "ئېكراننى ئۆچۈر", "Ekrany öçür", "Экранды өчүрүү", "Экранны сүндерү", "Экранды һүндерергә", "Экрана сӳнтерес", "خاموش کردن صفحه", "Ekrandı óshiriw", "Ekranni söndür", "Ekranı öshürüw", "", "Экранны өчюрюү", "", "Ekranı kapat", "خاموش کردن صفحه", "Ekranê bigire", "Απενεργοποίηση οθόνης", "خاموش کردن صفحه", "Хомӯш кардани экран", "Անջատել էկրանը", "کوژاندنەوەی شاشە", "ეკრანის გამორთვა", "Ekran bımire", "", "", "", "", "", "", "", "", "关闭屏幕", "स्क्रीन बंद", "إطفاء الشاشة", "স্ক্রিন বন্ধ", "اسکرین بند", "Matikan layar", "Zima skrini", "画面オフ", "ਸਕ੍ਰੀਨ ਬੰਦ", "स्क्रीन बंद", "స్క్రీన్ ఆఫ్", "Tắt màn hình", "Pateni layar", "Matikan skrin", "I-off ang screen", "화면 끄기", "திரையை அணை", "Kashe allo", "સ્ક્રીન બંધ", "ปิดหน้าจอ", "ಪರದೆ ಆಫ್", "سکرین بند کړئ", "ማያ አጥፋ", "", "Pa ìbòjú", "ဖန်သားပြင်ပိတ်", "", "Вимкнути екран", "", "സ്ക്രീൻ ഓഫ്", "", "", "स्क्रिन बन्द", "Gbanyụọ ihuenyo", "", "", "Vala isikrini", "", "Xidh shaashadda", "Cima isikrini", "Skerm af", "තිරය ක්‍රියාවිරහිත කරන්න", "បិទអេក្រង់", "כבה את המסך", "Изключи екрана", "Искључи екран", "Sluk skærm", ""},
	"launch":       {"Launch at startup", "Beim Start ausführen", "Başlangıçta çalıştır", "Başlanğıcda işə sal", "Iniciar con Windows", "Lancer au démarrage", "Uruchom przy starcie", "Запускать при старте", "Iniciar com o Windows", "Avvia all'avvio", "Starten bij opstarten", "Pornește la startup", "Indítás a rendszerrel", "Starta vid uppstart", "Spustit při startu", "Inicia en arrencar", "Ishga tushganda boshlash", "Іске қосылғанда бастау", "قوزغالغاندا ئىجرا قىل", "Başlanda işlet", "Иштеткенде баштоо", "Башлангач эшләтү", "Старт ваҡытында эшләтергә", "Пуск вăхăтĕнче", "هنگام راه‌اندازی اجرا کن", "Baslanǵanda ishletiw", "Başlanğıçta işlet", "Başlanǵanda", "", "Башланыуда", "", "Başlanğıçta işlet", "اجرا هنگام راه‌اندازی", "Di destpêkê de bimeşîne", "Εκκίνηση με τα Windows", "اجرا هنگام راه‌اندازی", "Оғоз ҳангоми боргирӣ", "Գործարկել համակարգի մեկնարկին", "لە دەستپێکدا کار بکە", "გაშვება სისტემის ჩატვირთვისას", "Destpêkerde bıxebite", "", "", "", "", "", "", "", "", "开机启动", "स्टार्ट-अप पर चलाएँ", "التشغيل عند بدء النظام", "স্টার্ট-আপে চালু করুন", "اسٹارٹ اپ پر چلائیں", "Jalankan saat memulai", "Anza wakati wa kuwasha", "起動時に実行", "ਸ਼ੁਰੂਆਤ ਤੇ ਚਲਾਓ", "सुरू होताना चालवा", "ప్రారంభంలో అమలు చేయి", "Chạy khi khởi động", "Mlaku pas wiwitan", "Mulakan semasa permulaan", "Patakbuhin sa pagsisimula", "시작 시 실행", "தொடக்கத்தில் இயக்கு", "Fara a farawa", "શરૂ થતી વખતે ચલાવો", "เปิดเมื่อเริ่มระบบ", "ಪ್ರಾರಂಭದಲ್ಲಿ ಚಲಾಯಿಸಿ", "د پیل پر مهال چل کړئ", "ሲጀምር አሂድ", "", "Bẹ̀rẹ̀ nígbà ìbẹ̀rẹ̀", "စတင်ချိန်တွင်ဖွင့်", "", "Запускати під час старту", "", "ആരംഭത്തിൽ പ്രവർത്തിപ്പിക്കുക", "", "", "सुरु हुँदा चलाउनुहोस्", "Malite mgbe e bidoro", "", "", "Qala lapho uqala", "", "Ku bilow bilowga", "Qala xa kuqala", "Begin met opstart", "ආරම්භයේදී ධාවනය කරන්න", "ដំណើរការពេលចាប់ផ្តើម", "הפעל בעת האתחול", "Стартиране при вход", "Покрени при покретању", "Start ved opstart", "Launch at startup"},
	"mic":          {"Mic", "Mikro", "Mikrofon", "Mikrofon", "Micro", "Micro", "Mikrofon", "Микрофон", "Mic", "Mic", "Microfoon", "Microfon", "Mikrofon", "Mikrofon", "Mikrofon", "Micròfon", "Mikrofon", "Микрофон", "مىكروفون", "Mikrofon", "Микрофон", "Микрофон", "Микрофон", "Микрофон", "میکروفون", "Mikrofon", "Mikrofon", "Mikrofon", "", "Микрофон", "", "Mikrofon", "میکروفون", "Mîkrofon", "Μικρόφωνο", "میکروفون", "Микрофон", "Խոսափող", "مایکرۆفۆن", "მიკროფონი", "Mikrofon", "", "", "", "", "", "", "", "", "麦克风", "माइक", "الميكروفون", "মাইক", "مائیک", "Mikrofon", "Maikrofoni", "マイク", "ਮਾਈਕ", "माइक", "మైక్", "Micro", "Mikropon", "Mikrofon", "Mic", "마이크", "மைக்", "Makirufo", "માઇક", "ไมค์", "ಮೈಕ್", "مایکروفون", "ማይክሮፎን", "", "Gbohùngbohùn", "မိုက်", "", "Мікрофон", "", "മൈക്ക്", "", "", "माइक", "Maịkrọfon", "", "", "Imakrofoni", "", "Makarafoon", "Imakrofoni", "Mikrofoon", "මයික්‍රොෆෝනය", "មីក្រូហ្វូន", "מיקרופון", "Микрофон", "Микрофон", "Mikrofon", ""},
	"lock":         {"Lock", "Sperren", "Kilitle", "Kilidlə", "Bloquear", "Verrouiller", "Zablokuj", "Блокировка", "Bloquear", "Blocca", "Vergrendelen", "Blocare", "Zárolás", "Lås", "Zamknout", "Bloqueja", "Qulflash", "Құлыптау", "قۇلۇپلا", "Gulpla", "Кулпулоо", "Бикләү", "Бикләргә", "Хупасси", "قفل", "Qulıplaw", "Qulfla", "Qulplaw", "", "Блокълау", "", "Kilitle", "قفل", "Qifil bike", "Κλείδωμα", "قفل", "Қуфл", "Կողպել", "قوفڵ", "ჩაკეტვა", "Qıfıl ke", "", "", "", "", "", "", "", "", "锁定", "लॉक", "قفل", "লক", "لاک", "Kunci", "Funga", "ロック", "ਲਾਕ", "लॉक", "లాక్", "Khóa", "Kunci", "Kunci", "I-lock", "잠금", "பூட்டு", "Kulle", "લૉક", "ล็อก", "ಲಾಕ್", "قفل", "ቆልፍ", "", "Tì", "လော့ခ်ချ", "", "Заблокувати", "", "ലോക്ക്", "", "", "लक", "Mkpọchi", "", "", "Khiya", "", "Quful", "Khiya", "Sluit", "අගුළු දමන්න", "ចាក់សោ", "נעל", "Заключване", "Закључај", "Lås", ""},
	"languages":    {"Languages", "Sprachen", "Diller", "Dillər", "Idiomas", "Langues", "Języki", "Языки", "Idiomas", "Lingue", "Talen", "Limbi", "Nyelvek", "Språk", "Jazyky", "Idiomes", "Tillar", "Тілдер", "تىللار", "Diller", "Тилдер", "Телләр", "Телдәр", "Чӗлхесем", "زبان‌ها", "Tiller", "Tiller", "Tiller", "", "Тиллер", "", "Dilleri", "زبان‌ها", "Ziman", "Γλώσσες", "زبان‌ها", "Забонҳо", "Լեզուներ", "زمانەکان", "ენები", "Zıwan", "", "", "", "", "", "", "", "", "语言", "भाषाएँ", "اللغات", "ভাষা", "زبانیں", "Bahasa", "Lugha", "言語", "ਭਾਸ਼ਾਵਾਂ", "भाषा", "భాషలు", "Ngôn ngữ", "Basa", "Bahasa", "Mga wika", "언어", "மொழிகள்", "Harsuna", "ભાષાઓ", "ภาษา", "ಭಾಷೆಗಳು", "ژبې", "ቋንቋዎች", "", "Àwọn èdè", "ဘာသာစကားများ", "", "Мови", "", "ഭാഷകൾ", "", "", "भाषाहरू", "Asụsụ", "", "", "Izilimi", "", "Luqado", "Iilwimi", "Tale", "භාෂා", "ភាសា", "שפות", "Езици", "Језици", "Sprog", ""},
	"back":         {"Back", "Zurück", "Geri", "Geri", "Atrás", "Retour", "Wstecz", "Назад", "Voltar", "Indietro", "Terug", "Înapoi", "Vissza", "Tillbaka", "Zpět", "Enrere", "Orqaga", "Артқа", "قايتىش", "Yza", "Артка", "Артка", "Артҡа", "Таврӑнасси", "بازگشت", "Artqa", "Keri", "Artına", "", "Артха", "", "Geri", "بازگشت", "Vegere", "Πίσω", "بازگشت", "Бозгашт", "Հետ", "گەڕانەوە", "უკან", "Vegere", "", "", "", "", "", "", "", "", "返回", "वापस", "رجوع", "ফিরে যান", "واپس", "Kembali", "Rudi", "戻る", "ਪਿੱਛੇ", "मागे", "వెనుకకు", "Quay lại", "Bali", "Kembali", "Bumalik", "뒤로", "பின்செல்", "Koma", "પાછળ", "กลับ", "ಹಿಂದೆ", "شاته", "ተመለስ", "", "Padà", "နောက်သို့", "", "Назад", "", "പിന്നോട്ട്", "", "", "पछाडि", "Laghachi", "", "", "Emuva", "", "Dib u noqo", "Emva", "Terug", "ආපසු", "ត្រឡប់ក្រោយ", "חזור", "Назад", "Назад", "Tilbage", ""},
	"builtin":      {"Built-in display", "Integriertes Display", "Dahili ekran", "Daxili ekran", "Pantalla integrada", "Écran intégré", "Wbudowany ekran", "Встроенный экран", "Tela integrada", "Schermo integrato", "Ingebouwd scherm", "Ecran integrat", "Beépített kijelző", "Inbyggd skärm", "Vestavěný displej", "Pantalla integrada", "O‘rnatilgan ekran", "Кіріктірілген экран", "ئىچكى ئېكران", "Içerki ekran", "Орнотулган экран", "Эчке экран", "Эске экран", "Ӗлӗк экран", "صفحه داخلی", "Ishki ekran", "İçki ekran", "İçki ekran", "", "Ичинги экран", "", "İçki ekran", "نمایشگر داخلی", "Ekrana çêkirî", "Ενσωματωμένη οθόνη", "صفحه داخلی", "Экрани дарунсохт", "Ներկառուցված էկրան", "شاشەی ناوەکی", "ჩაშენებული ეკრანი", "Ekrano verêni", "", "", "", "", "", "", "", "", "内置显示器", "इनबिल्ट डिस्प्ले", "الشاشة المدمجة", "বিল্ট-ইন ডিসপ্লে", "بلٹ اِن ڈسپلے", "Layar bawaan", "Skrini ya ndani", "内蔵ディスプレイ", "ਇਨਬਿਲਟ ਡਿਸਪਲੇ", "इनबिल्ट डिस्प्ले", "అంతర్నిర్మిత డిస్‌ప్లే", "Màn hình tích hợp", "Layar internal", "Paparan terbina dalam", "Built-in na display", "내장 디스플레이", "உள்ளமைந்த காட்சி", "Allon da aka gina", "ઇનબિલ્ટ ડિસ્પ્લે", "จอภาพในตัว", "ಅಂತರ್ನಿರ್ಮಿತ ಪ್ರದರ್ಶನ", "ایښودل شوی سکرین", "አብሮ የተሰራ ማያ", "", "Ìbòjú inú", "ပါဝင်သောဖန်သားပြင်", "", "Вбудований екран", "", "ഇൻബിൽറ്റ് ഡിസ്പ്ലേ", "", "", "इनबिल्ट डिस्प्ले", "Ihuenyo e wuru ewu", "", "", "Isikrini esakhelwe ngaphakathi", "", "Shaashad gudaha ah", "Isikrini esakhelwe ngaphakathi", "Ingeboude skerm", "ඇතුළත් තිරය", "អេក្រង់ភ្ជាប់មកស្រាប់", "מסך מובנה", "Вграден екран", "Уграђени екран", "Indbygget skærm", ""},
	"looking":      {"Looking for displays…", "Displays werden gesucht…", "Ekranlar aranıyor…", "Ekranlar axtarılır…", "Buscando pantallas…", "Recherche des écrans…", "Szukanie ekranów…", "Поиск мониторов…", "Procurando monitores…", "Ricerca degli schermi…", "Schermen zoeken…", "Se caută ecrane…", "Kijelzők keresése…", "Söker efter skärmar…", "Hledání displejů…", "S'estan cercant pantalles…", "Ekranlar qidirilmoqda…", "Экрандар ізделуде…", "ئېكرانلارنى ئىزدەۋاتىدۇ…", "Ekranlar gözlenýär…", "Экрандар изделүүдө…", "Экраннар эзләнә…", "Экрандар эҙләнә…", "Экрансене шырать…", "در حال جستجوی صفحه‌ها…", "Ekranlar izlenip atır…", "Ekranlar qıdırıla…", "Ekranlar izleniw…", "", "Экранла ызлана…", "", "Ekranlar aranır…", "در حال جستجوی نمایشگرها…", "Li ekranan digere…", "Αναζήτηση οθονών…", "جستجوی صفحه‌ها…", "Ҷустуҷӯи экранҳо…", "Էկրանների որոնում…", "گەڕان بە شوێن شاشەکاندا…", "ეკრანების ძიება…", "Ekran vınd kena…", "", "", "", "", "", "", "", "", "正在查找显示器…", "डिस्प्ले खोजे जा रहे हैं…", "جارٍ البحث عن الشاشات…", "ডিসপ্লে খোঁজা হচ্ছে…", "ڈسپلے تلاش کیے جا رہے ہیں…", "Mencari layar…", "Inatafuta skrini…", "ディスプレイを検索中…", "ਡਿਸਪਲੇ ਲੱਭੇ ਜਾ ਰਹੇ ਹਨ…", "डिस्प्ले शोधत आहे…", "డిస్‌ప్లేల కోసం వెతుకుతోంది…", "Đang tìm màn hình…", "Nggoleki layar…", "Mencari paparan…", "Naghahanap ng mga display…", "디스플레이 찾는 중…", "காட்சிகளைத் தேடுகிறது…", "Ana neman allo…", "ડિસ્પ્લે શોધી રહ્યા છીએ…", "กำลังค้นหาจอภาพ…", "ಪ್ರದರ್ಶನಗಳನ್ನು ಹುಡುಕಲಾಗುತ್ತಿದೆ…", "د سکرینونو لټون…", "ማያዎችን በመፈለግ ላይ…", "", "Ń wá àwọn ìbòjú…", "ဖန်သားပြင်ရှာနေသည်…", "", "Пошук екранів…", "", "ഡിസ്പ്ലേകൾ തിരയുന്നു…", "", "", "डिस्प्लेहरू खोज्दै…", "Na-achọ ihuenyo…", "", "", "Iyatesha izikrini…", "", "Raadinta shaashadaha…", "Ukukhangela izikrini…", "Soek na skerms…", "තිර සොයමින්…", "កំពុងស្វែងរកអេក្រង់…", "מחפש מסכים…", "Търсене на екрани…", "Претраживање екрана…", "Søger efter skærme…", ""},
	"nodisp":       {"No adjustable displays found. Switch on DDC/CI in the monitor's own menu.", "Keine einstellbaren Displays gefunden. Aktivieren Sie DDC/CI im Menü des Monitors.", "Ayarlanabilir ekran bulunamadı. Monitörün kendi menüsünden DDC/CI'yi açın.", "Tənzimlənə bilən ekran tapılmadı. Monitorun öz menyusundan DDC/CI-ni aktiv edin.", "No se encontraron pantallas ajustables. Activa DDC/CI en el menú del monitor.", "Aucun écran réglable trouvé. Activez DDC/CI dans le menu du moniteur.", "Nie znaleziono regulowanych ekranów. Włącz DDC/CI w menu monitora.", "Регулируемые мониторы не найдены. Включите DDC/CI в меню монитора.", "Nenhum monitor ajustável encontrado. Ative o DDC/CI no menu do monitor.", "Nessuno schermo regolabile trovato. Attiva DDC/CI nel menu del monitor.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "نمایشگر قابل تنظیمی پیدا نشد. DDC/CI را در منوی مانیتور روشن کنید.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "未找到可调节的显示器。请在显示器菜单中开启 DDC/CI。", "समायोज्य डिस्प्ले नहीं मिला। मॉनिटर के अपने मेनू में DDC/CI चालू करें।", "لم يتم العثور على شاشات قابلة للضبط. فعّل DDC/CI من قائمة الشاشة.", "সামঞ্জস্যযোগ্য ডিসপ্লে পাওয়া যায়নি। মনিটরের মেনুতে DDC/CI চালু করুন।", "قابلِ ایڈجسٹ ڈسپلے نہیں ملا۔ مانیٹر کے مینو میں DDC/CI آن کریں۔", "Layar yang dapat diatur tidak ditemukan. Aktifkan DDC/CI di menu monitor.", "Hakuna skrini inayoweza kurekebishwa iliyopatikana. Washa DDC/CI kwenye menyu ya kifuatilizi.", "調整可能なディスプレイが見つかりません。モニターのメニューでDDC/CIを有効にしてください。", "ਐਡਜਸਟ ਕਰਨ ਯੋਗ ਡਿਸਪਲੇ ਨਹੀਂ ਮਿਲਿਆ। ਮਾਨੀਟਰ ਦੇ ਮੀਨੂ ਵਿੱਚ DDC/CI ਚਾਲੂ ਕਰੋ।", "समायोजित करता येणारा डिस्प्ले सापडला नाही. मॉनिटरच्या मेनूमध्ये DDC/CI चालू करा.", "సర్దుబాటు చేయగల డిస్‌ప్లే కనుగొనబడలేదు. మానిటర్ మెనూలో DDC/CIని ఆన్ చేయండి.", "Không tìm thấy màn hình có thể điều chỉnh. Hãy bật DDC/CI trong menu màn hình.", "Ora ana layar sing bisa diatur. Aktifake DDC/CI ing menu monitor.", "", "Walang nahanap na maaaring i-adjust na display. I-on ang DDC/CI sa menu ng monitor.", "조절 가능한 디스플레이를 찾을 수 없습니다. 모니터 메뉴에서 DDC/CI를 켜세요.", "சரிசெய்யக்கூடிய காட்சி எதுவும் இல்லை. மானிட்டர் மெனுவில் DDC/CI ஐ இயக்கவும்.", "Ba a sami allon da za a iya daidaita ba. Kunna DDC/CI a menu na na'urar duba.", "સમાયોજિત કરી શકાય તેવું ડિસ્પ્લે મળ્યું નથી. મોનિટરના મેનૂમાં DDC/CI ચાલુ કરો.", "ไม่พบจอภาพที่ปรับได้ โปรดเปิด DDC/CI ในเมนูของจอภาพ", "ಹೊಂದಿಸಬಹುದಾದ ಪ್ರದರ್ಶನ ಕಂಡುಬಂದಿಲ್ಲ. ಮಾನಿಟರ್ ಮೆನುವಿನಲ್ಲಿ DDC/CI ಆನ್ ಮಾಡಿ.", "", "", "", "", "ချိန်ညှိနိုင်သော ဖန်သားပြင် မတွေ့ပါ။ မော်နီတာမီနူးတွင် DDC/CI ဖွင့်ပါ။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"helptitle":    {"How Lumistar works", "So funktioniert Lumistar", "Lumistar nasıl çalışır", "Lumistar necə işləyir", "Cómo funciona Lumistar", "Comment fonctionne Lumistar", "Jak działa Lumistar", "Как работает Lumistar", "Como o Lumistar funciona", "Come funziona Lumistar", "Zo werkt Lumistar", "Cum funcționează Lumistar", "Így működik a Lumistar", "Så fungerar Lumistar", "Jak Lumistar funguje", "Com funciona Lumistar", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "Lumistar چگونه کار می‌کند", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "Lumistar 的工作方式", "Lumistar कैसे काम करता है", "كيف يعمل Lumistar", "Lumistar কীভাবে কাজ করে", "Lumistar کیسے کام کرتا ہے", "Cara kerja Lumistar", "Jinsi Lumistar inavyofanya kazi", "Lumistarの使い方", "Lumistar ਕਿਵੇਂ ਕੰਮ ਕਰਦਾ ਹੈ", "Lumistar कसे काम करते", "Lumistar ఎలా పనిచేస్తుంది", "Cách Lumistar hoạt động", "Cara kerja Lumistar", "", "Paano gumagana ang Lumistar", "Lumistar 사용 방법", "Lumistar எவ்வாறு செயல்படுகிறது", "Yadda Lumistar ke aiki", "Lumistar કેવી રીતે કામ કરે છે", "Lumistar ทำงานอย่างไร", "Lumistar ಹೇಗೆ ಕೆಲಸ ಮಾಡುತ್ತದೆ", "", "", "", "", "Lumistar အလုပ်လုပ်ပုံ", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"intro":        {"Lumistar controls your screen brightness and volume from the system tray. Click its icon to open or close this panel.", "Lumistar steuert Helligkeit und Lautstärke direkt aus dem Infobereich. Klicken Sie auf das Symbol, um dieses Panel zu öffnen oder zu schließen.", "Lumistar, ekran parlaklığını ve sesi sistem tepsisinden kontrol eder. Bu paneli açmak veya kapatmak için simgesine tıklayın.", "Lumistar ekran parlaqlığını və səsi sistem tepsisindən idarə edir. Paneli açmaq və ya bağlamaq üçün işarəsinə klikləyin.", "Lumistar controla el brillo y el volumen desde la bandeja del sistema. Haz clic en su icono para abrir o cerrar este panel.", "Lumistar règle la luminosité et le volume depuis la zone de notification. Cliquez sur son icône pour ouvrir ou fermer ce panneau.", "Lumistar steruje jasnością ekranu i głośnością z obszaru powiadomień. Kliknij jego ikonę, aby otworzyć lub zamknąć ten panel.", "Lumistar управляет яркостью экрана и громкостью из системного трея. Щёлкните его значок, чтобы открыть или закрыть панель.", "O Lumistar controla o brilho da tela e o volume pela bandeja do sistema. Clique no ícone para abrir ou fechar este painel.", "Lumistar controlla luminosità e volume dall'area di notifica. Fai clic sulla sua icona per aprire o chiudere questo pannello.", "Lumistar regelt de helderheid en het volume van je scherm vanuit het systeemvak. Klik op het pictogram om dit paneel te openen of te sluiten.", "Lumistar controlează luminozitatea ecranului și volumul din zona de notificare. Faceți clic pe pictogramă pentru a deschide sau închide acest panou.", "A Lumistar a tálcáról szabályozza a képernyő fényerejét és a hangerőt. Kattintson az ikonjára a panel megnyitásához vagy bezárásához.", "Lumistar styr skärmens ljusstyrka och volymen från aktivitetsfältet. Klicka på ikonen för att öppna eller stänga panelen.", "Lumistar ovládá jas obrazovky a hlasitost z oznamovací oblasti. Kliknutím na ikonu panel otevřete nebo zavřete.", "Lumistar controla la brillantor de la pantalla i el volum des de la safata del sistema. Fes clic a la seva icona per obrir o tancar aquest tauler.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "Lumistar روشنایی صفحه و میزان صدا را از سینی سیستم کنترل می‌کند. برای باز یا بسته کردن این پنل روی نمادش کلیک کنید.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "Lumistar 可在系统托盘中控制屏幕亮度和音量。点击其图标即可打开或关闭此面板。", "Lumistar सिस्टम ट्रे से स्क्रीन की चमक और आवाज़ को नियंत्रित करता है। इस पैनल को खोलने या बंद करने के लिए उसके आइकन पर क्लिक करें।", "يتحكم Lumistar في سطوع الشاشة ومستوى الصوت من علبة النظام. انقر على أيقونته لفتح هذه اللوحة أو إغلاقها.", "Lumistar সিস্টেম ট্রে থেকে স্ক্রিনের উজ্জ্বলতা ও ভলিউম নিয়ন্ত্রণ করে। এই প্যানেল খুলতে বা বন্ধ করতে এর আইকনে ক্লিক করুন।", "Lumistar سسٹم ٹرے سے اسکرین کی روشنی اور آواز کنٹرول کرتا ہے۔ اس پینل کو کھولنے یا بند کرنے کے لیے اس کے آئیکن پر کلک کریں۔", "Lumistar mengatur kecerahan layar dan volume dari baki sistem. Klik ikonnya untuk membuka atau menutup panel ini.", "Lumistar hudhibiti mwangaza wa skrini na sauti kutoka kwenye trei ya mfumo. Bofya aikoni yake kufungua au kufunga paneli hii.", "Lumistarはシステムトレイから画面の明るさと音量を操作します。アイコンをクリックするとこのパネルを開閉できます。", "Lumistar ਸਿਸਟਮ ਟ੍ਰੇ ਤੋਂ ਸਕ੍ਰੀਨ ਦੀ ਚਮਕ ਅਤੇ ਆਵਾਜ਼ ਨੂੰ ਕੰਟਰੋਲ ਕਰਦਾ ਹੈ। ਇਸ ਪੈਨਲ ਨੂੰ ਖੋਲ੍ਹਣ ਜਾਂ ਬੰਦ ਕਰਨ ਲਈ ਇਸਦੇ ਆਈਕਨ 'ਤੇ ਕਲਿੱਕ ਕਰੋ।", "Lumistar सिस्टम ट्रेमधून स्क्रीनची चमक आणि आवाज नियंत्रित करते. हा पॅनेल उघडण्यासाठी किंवा बंद करण्यासाठी त्याच्या आयकॉनवर क्लिक करा.", "Lumistar సిస్టమ్ ట్రే నుండి స్క్రీన్ ప్రకాశం మరియు వాల్యూమ్‌ను నియంత్రిస్తుంది. ఈ ప్యానెల్‌ను తెరవడానికి లేదా మూసివేయడానికి దాని ఐకాన్‌ను క్లిక్ చేయండి.", "Lumistar điều khiển độ sáng màn hình và âm lượng từ khay hệ thống. Nhấp vào biểu tượng để mở hoặc đóng bảng này.", "Lumistar ngatur padhange layar lan volume saka baki sistem. Klik ikoné kanggo mbukak utawa nutup panel iki.", "", "Kinokontrol ng Lumistar ang liwanag ng screen at lakas ng tunog mula sa system tray. I-click ang icon nito para buksan o isara ang panel na ito.", "Lumistar는 시스템 트레이에서 화면 밝기와 볼륨을 제어합니다. 아이콘을 클릭하면 이 패널이 열리고 닫힙니다.", "Lumistar சிஸ்டம் ட்ரேயிலிருந்து திரை பிரகாசத்தையும் ஒலியளவையும் கட்டுப்படுத்துகிறது. இந்த பேனலைத் திறக்க அல்லது மூட அதன் ஐகானைக் கிளிக் செய்யவும்.", "Lumistar yana sarrafa hasken allo da ƙarar sauti daga tiren tsarin. Danna alamarsa don buɗe ko rufe wannan allon.", "Lumistar સિસ્ટમ ટ્રેમાંથી સ્ક્રીનની તેજ અને વોલ્યુમ નિયંત્રિત કરે છે. આ પેનલ ખોલવા અથવા બંધ કરવા તેના આઇકન પર ક્લિક કરો.", "Lumistar ควบคุมความสว่างหน้าจอและระดับเสียงจากซิสเต็มเทรย์ คลิกไอคอนเพื่อเปิดหรือปิดแผงนี้", "Lumistar ಸಿಸ್ಟಂ ಟ್ರೇಯಿಂದ ಪರದೆಯ ಹೊಳಪು ಮತ್ತು ವಾಲ್ಯೂಮ್ ನಿಯಂತ್ರಿಸುತ್ತದೆ. ಈ ಪ್ಯಾನೆಲ್ ತೆರೆಯಲು ಅಥವಾ ಮುಚ್ಚಲು ಅದರ ಐಕಾನ್ ಕ್ಲಿಕ್ ಮಾಡಿ.", "", "", "", "", "Lumistar သည် system tray မှ မျက်နှာပြင်အလင်းနှင့် အသံကို ထိန်းချုပ်ပေးသည်။ ဤပန်နယ်ကို ဖွင့်ရန် သို့မဟုတ် ပိတ်ရန် ၎င်း၏ အိုင်ကွန်ကို နှိပ်ပါ။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_brightness": {"One slider per display. The 10 to 100 buttons set the display chosen below them (All or one display). External monitors need DDC/CI switched on.", "Ein Regler pro Display. Die Tasten 10 bis 100 stellen alle Displays gleichzeitig ein. Externe Monitore benötigen aktiviertes DDC/CI.", "Her ekran için bir kaydırıcı. 10–100 düğmeleri tüm ekranları aynı anda ayarlar. Harici monitörlerde DDC/CI açık olmalıdır.", "Hər ekran üçün bir sürüşdürücü. 10–100 düymələri bütün ekranları eyni anda tənzimləyir. Xarici monitorlarda DDC/CI aktiv olmalıdır.", "Un control deslizante por pantalla. Los botones de 10 a 100 ajustan todas las pantallas a la vez. Los monitores externos necesitan DDC/CI activado.", "Un curseur par écran. Les boutons 10 à 100 règlent tous les écrans à la fois. Les moniteurs externes nécessitent DDC/CI activé.", "Jeden suwak na ekran. Przyciski od 10 do 100 ustawiają wszystkie ekrany naraz. Monitory zewnętrzne wymagają włączonego DDC/CI.", "Один ползунок на каждый экран. Кнопки от 10 до 100 задают яркость всех экранов сразу. Для внешних мониторов должен быть включён DDC/CI.", "Um controle deslizante por monitor. Os botões de 10 a 100 ajustam todos os monitores de uma vez. Monitores externos precisam do DDC/CI ativado.", "Un cursore per ogni schermo. I pulsanti da 10 a 100 regolano tutti gli schermi insieme. I monitor esterni richiedono DDC/CI attivo.", "Eén schuifregelaar per scherm. De knoppen 10 tot 100 stellen alle schermen tegelijk in. Externe monitors hebben DDC/CI nodig.", "Un cursor pentru fiecare ecran. Butoanele de la 10 la 100 setează toate ecranele odată. Monitoarele externe necesită DDC/CI activat.", "Kijelzőnként egy csúszka. A 10–100 gombok az összes kijelzőt egyszerre állítják. A külső monitorokon be kell kapcsolni a DDC/CI-t.", "Ett reglage per skärm. Knapparna 10 till 100 ställer in alla skärmar samtidigt. Externa bildskärmar kräver att DDC/CI är på.", "Jeden posuvník na displej. Tlačítka 10 až 100 nastaví všechny displeje najednou. Externí monitory potřebují zapnuté DDC/CI.", "Un control lliscant per pantalla. Els botons del 10 al 100 ajusten totes les pantalles alhora. Els monitors externs necessiten DDC/CI activat.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "برای هر نمایشگر یک لغزنده. دکمه‌های ۱۰ تا ۱۰۰ همه نمایشگرها را یکجا تنظیم می‌کنند. مانیتورهای خارجی باید DDC/CI روشن داشته باشند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "每个显示器一个滑块。10 到 100 的按钮可一次设置所有显示器。外接显示器需开启 DDC/CI。", "हर डिस्प्ले के लिए एक स्लाइडर। 10 से 100 के बटन सभी डिस्प्ले को एक साथ सेट करते हैं। बाहरी मॉनिटर में DDC/CI चालू होना चाहिए।", "شريط تمرير لكل شاشة. أزرار 10 إلى 100 تضبط كل الشاشات دفعة واحدة. تحتاج الشاشات الخارجية إلى تفعيل DDC/CI.", "প্রতিটি ডিসপ্লের জন্য একটি স্লাইডার। ১০ থেকে ১০০ বোতাম সব ডিসপ্লে একসাথে সেট করে। বাহ্যিক মনিটরে DDC/CI চালু থাকতে হবে।", "ہر ڈسپلے کے لیے ایک سلائیڈر۔ 10 سے 100 کے بٹن تمام ڈسپلے ایک ساتھ سیٹ کرتے ہیں۔ بیرونی مانیٹر میں DDC/CI آن ہونا چاہیے۔", "Satu penggeser per layar. Tombol 10 sampai 100 mengatur semua layar sekaligus. Monitor eksternal memerlukan DDC/CI aktif.", "Kitelezi kimoja kwa kila skrini. Vitufe vya 10 hadi 100 huweka skrini zote kwa pamoja. Vifuatilizi vya nje vinahitaji DDC/CI iwashwe.", "ディスプレイごとに1つのスライダー。10〜100のボタンで全ディスプレイを一度に設定します。外付けモニターはDDC/CIを有効にしてください。", "ਹਰ ਡਿਸਪਲੇ ਲਈ ਇੱਕ ਸਲਾਈਡਰ। 10 ਤੋਂ 100 ਬਟਨ ਸਾਰੇ ਡਿਸਪਲੇ ਇੱਕੋ ਵਾਰ ਸੈੱਟ ਕਰਦੇ ਹਨ। ਬਾਹਰੀ ਮਾਨੀਟਰ ਵਿੱਚ DDC/CI ਚਾਲੂ ਹੋਣਾ ਚਾਹੀਦਾ ਹੈ।", "प्रत्येक डिस्प्लेसाठी एक स्लायडर. 10 ते 100 बटणे सर्व डिस्प्ले एकाच वेळी सेट करतात. बाह्य मॉनिटरमध्ये DDC/CI चालू असणे आवश्यक आहे.", "ప్రతి డిస్‌ప్లేకు ఒక స్లైడర్. 10 నుండి 100 బటన్లు అన్ని డిస్‌ప్లేలను ఒకేసారి సెట్ చేస్తాయి. బాహ్య మానిటర్లలో DDC/CI ఆన్‌లో ఉండాలి.", "Mỗi màn hình một thanh trượt. Các nút từ 10 đến 100 đặt tất cả màn hình cùng lúc. Màn hình ngoài cần bật DDC/CI.", "Siji panggeser kanggo saben layar. Tombol 10 nganti 100 ngatur kabeh layar bebarengan. Monitor njaba kudu ngaktifake DDC/CI.", "", "Isang slider para sa bawat display. Ang mga button na 10 hanggang 100 ay nagse-set ng lahat ng display nang sabay. Kailangang naka-on ang DDC/CI sa mga external monitor.", "디스플레이마다 슬라이더 하나. 10~100 버튼은 모든 디스플레이를 한 번에 설정합니다. 외부 모니터는 DDC/CI를 켜야 합니다.", "ஒவ்வொரு காட்சிக்கும் ஒரு ஸ்லைடர். 10 முதல் 100 பொத்தான்கள் அனைத்து காட்சிகளையும் ஒரே நேரத்தில் அமைக்கும். வெளிப்புற மானிட்டர்களில் DDC/CI இயக்கப்பட்டிருக்க வேண்டும்.", "Mai zamiya ɗaya ga kowane allo. Maɓallan 10 zuwa 100 suna saita dukkan allo a lokaci guda. Na'urorin duba na waje suna buƙatar DDC/CI a kunne.", "દરેક ડિસ્પ્લે માટે એક સ્લાઇડર. 10 થી 100 બટનો બધા ડિસ્પ્લે એકસાથે સેટ કરે છે. બાહ્ય મોનિટરમાં DDC/CI ચાલુ હોવું જોઈએ.", "สไลเดอร์หนึ่งตัวต่อจอภาพหนึ่งจอ ปุ่ม 10 ถึง 100 ตั้งค่าทุกจอพร้อมกัน จอภายนอกต้องเปิด DDC/CI", "ಪ್ರತಿ ಡಿಸ್‌ಪ್ಲೇಗೆ ಒಂದು ಸ್ಲೈಡರ್. 10 ರಿಂದ 100 ಬಟನ್‌ಗಳು ಎಲ್ಲಾ ಡಿಸ್‌ಪ್ಲೇಗಳನ್ನು ಒಟ್ಟಿಗೆ ಹೊಂದಿಸುತ್ತವೆ. ಹೊರಗಿನ ಮಾನಿಟರ್‌ಗಳಲ್ಲಿ DDC/CI ಆನ್ ಆಗಿರಬೇಕು.", "", "", "", "", "ဖန်သားပြင်တစ်ခုစီအတွက် slider တစ်ခု။ ၁၀ မှ ၁၀၀ ခလုတ်များသည် ဖန်သားပြင်အားလုံးကို တစ်ပြိုင်နက် သတ်မှတ်သည်။ ပြင်ပမော်နီတာများတွင် DDC/CI ဖွင့်ထားရမည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_volume":     {"Sets the master volume. The 10 to 100 buttons jump to that level.", "Stellt die Gesamtlautstärke ein. Die Tasten 10 bis 100 springen direkt auf diesen Wert.", "Ana sesi ayarlar. 10–100 düğmeleri doğrudan o seviyeye atlar.", "Əsas səsi tənzimləyir. 10–100 düymələri birbaşa həmin səviyyəyə keçir.", "Ajusta el volumen general. Los botones de 10 a 100 saltan a ese nivel.", "Règle le volume principal. Les boutons 10 à 100 passent directement à ce niveau.", "Ustawia głośność główną. Przyciski od 10 do 100 przeskakują do tego poziomu.", "Задаёт общую громкость. Кнопки от 10 до 100 сразу устанавливают этот уровень.", "Define o volume geral. Os botões de 10 a 100 vão direto para esse nível.", "Imposta il volume principale. I pulsanti da 10 a 100 passano subito a quel livello.", "Stelt het hoofdvolume in. De knoppen 10 tot 100 springen naar dat niveau.", "Setează volumul principal. Butoanele de la 10 la 100 sar direct la acel nivel.", "Beállítja a fő hangerőt. A 10–100 gombok közvetlenül erre a szintre ugranak.", "Ställer in huvudvolymen. Knapparna 10 till 100 hoppar direkt till den nivån.", "Nastaví hlavní hlasitost. Tlačítka 10 až 100 skočí přímo na danou úroveň.", "Ajusta el volum general. Els botons del 10 al 100 salten a aquest nivell.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "صدای اصلی را تنظیم می‌کند. دکمه‌های ۱۰ تا ۱۰۰ مستقیم به همان سطح می‌روند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "设置主音量。10 到 100 的按钮可直接跳到该音量。", "मुख्य आवाज़ सेट करता है। 10 से 100 के बटन सीधे उस स्तर पर जाते हैं।", "يضبط مستوى الصوت الرئيسي. أزرار 10 إلى 100 تنتقل مباشرة إلى هذا المستوى.", "মাস্টার ভলিউম সেট করে। ১০ থেকে ১০০ বোতাম সরাসরি সেই স্তরে যায়।", "مرکزی آواز سیٹ کرتا ہے۔ 10 سے 100 کے بٹن سیدھا اسی سطح پر جاتے ہیں۔", "Mengatur volume utama. Tombol 10 sampai 100 langsung ke level itu.", "Huweka sauti kuu. Vitufe vya 10 hadi 100 huruka moja kwa moja hadi kiwango hicho.", "マスター音量を設定します。10〜100のボタンでその音量にすぐ切り替わります。", "ਮੁੱਖ ਆਵਾਜ਼ ਸੈੱਟ ਕਰਦਾ ਹੈ। 10 ਤੋਂ 100 ਬਟਨ ਸਿੱਧੇ ਉਸ ਪੱਧਰ 'ਤੇ ਜਾਂਦੇ ਹਨ।", "मुख्य आवाज सेट करते. 10 ते 100 बटणे थेट त्या पातळीवर जातात.", "ప్రధాన వాల్యూమ్‌ను సెట్ చేస్తుంది. 10 నుండి 100 బటన్లు నేరుగా ఆ స్థాయికి వెళ్తాయి.", "Đặt âm lượng chính. Các nút từ 10 đến 100 chuyển ngay đến mức đó.", "Ngatur volume utama. Tombol 10 nganti 100 langsung menyang tingkat iku.", "", "Itinatakda ang master volume. Ang mga button na 10 hanggang 100 ay direktang lumilipat sa antas na iyon.", "마스터 볼륨을 설정합니다. 10~100 버튼은 해당 값으로 바로 이동합니다.", "முதன்மை ஒலியளவை அமைக்கிறது. 10 முதல் 100 பொத்தான்கள் நேரடியாக அந்த நிலைக்குச் செல்லும்.", "Yana saita babbar ƙarar sauti. Maɓallan 10 zuwa 100 suna tsallakawa kai tsaye zuwa wannan matakin.", "મુખ્ય વોલ્યુમ સેટ કરે છે. 10 થી 100 બટનો સીધા તે સ્તર પર જાય છે.", "ตั้งระดับเสียงหลัก ปุ่ม 10 ถึง 100 จะข้ามไปยังระดับนั้นทันที", "ಮುಖ್ಯ ವಾಲ್ಯೂಮ್ ಹೊಂದಿಸುತ್ತದೆ. 10 ರಿಂದ 100 ಬಟನ್‌ಗಳು ನೇರವಾಗಿ ಆ ಮಟ್ಟಕ್ಕೆ ಹೋಗುತ್ತವೆ.", "", "", "", "", "အဓိကအသံကို သတ်မှတ်သည်။ ၁၀ မှ ၁၀၀ ခလုတ်များသည် ထိုအဆင့်သို့ တိုက်ရိုက်သွားသည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_mute":       {"Mutes the speakers and the microphone. Press again to unmute the speakers; the microphone stays muted. Your volume level is kept.", "Schaltet alle Töne stumm und wieder an. Die Lautstärke bleibt erhalten.", "Tüm sesi kapatır ve geri açar. Ses seviyeniz korunur.", "Bütün səsi söndürür və geri qaytarır. Səs səviyyəsi saxlanılır.", "Silencia todo el sonido y lo restaura. Se conserva el nivel de volumen.", "Coupe tout le son et le rétablit. Le niveau du volume est conservé.", "Wycisza cały dźwięk i go przywraca. Poziom głośności zostaje zachowany.", "Отключает весь звук и возвращает его. Уровень громкости сохраняется.", "Silencia todo o som e o restaura. O nível do volume é mantido.", "Silenzia tutti i suoni e li ripristina. Il livello del volume viene mantenuto.", "Dempt al het geluid en zet het weer aan. Je volumeniveau blijft behouden.", "Dezactivează tot sunetul și îl restabilește. Nivelul volumului se păstrează.", "Elnémítja az összes hangot, majd visszaállítja. A hangerőszint megmarad.", "Tystar allt ljud och återställer det. Din volymnivå behålls.", "Ztlumí veškerý zvuk a znovu ho zapne. Úroveň hlasitosti zůstane zachována.", "Silencia tot el so i el restaura. Es conserva el nivell de volum.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "همه صداها را بی‌صدا می‌کند و دوباره برمی‌گرداند. سطح صدا حفظ می‌شود.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "将所有声音静音并可恢复。音量大小保持不变。", "सारी आवाज़ बंद करता है और फिर चालू करता है। आवाज़ का स्तर बना रहता है।", "يكتم كل الأصوات ويعيدها. يبقى مستوى الصوت محفوظاً.", "সব শব্দ বন্ধ করে ও আবার চালু করে। ভলিউমের স্তর অপরিবর্তিত থাকে।", "تمام آواز بند کرتا ہے اور دوبارہ چالو کرتا ہے۔ آواز کی سطح برقرار رہتی ہے۔", "Membisukan semua suara dan memulihkannya. Level volume tetap tersimpan.", "Hunyamazisha sauti zote na kuzirudisha. Kiwango cha sauti hubaki.", "すべての音を消音し、元に戻します。音量は保持されます。", "ਸਾਰੀ ਆਵਾਜ਼ ਬੰਦ ਕਰਦਾ ਹੈ ਅਤੇ ਮੁੜ ਚਾਲੂ ਕਰਦਾ ਹੈ। ਆਵਾਜ਼ ਦਾ ਪੱਧਰ ਬਣਿਆ ਰਹਿੰਦਾ ਹੈ।", "सर्व आवाज बंद करते आणि पुन्हा चालू करते. आवाजाची पातळी तशीच राहते.", "అన్ని శబ్దాలను మ్యూట్ చేసి తిరిగి ఆన్ చేస్తుంది. వాల్యూమ్ స్థాయి అలాగే ఉంటుంది.", "Tắt toàn bộ âm thanh và bật lại. Mức âm lượng được giữ nguyên.", "Mateni kabeh swara lan mbalekake maneh. Tingkat volume tetep disimpen.", "", "Pinapatay ang lahat ng tunog at ibinabalik ito. Nananatili ang antas ng volume.", "모든 소리를 음소거하고 다시 켭니다. 볼륨 수준은 유지됩니다.", "எல்லா ஒலியையும் அடக்கி மீண்டும் இயக்குகிறது. ஒலியளவு நிலை அப்படியே இருக்கும்.", "Yana rufe duk sauti kuma yana dawo da shi. Matakin ƙara yana nan yadda yake.", "બધો અવાજ બંધ કરે છે અને ફરી ચાલુ કરે છે. વોલ્યુમ સ્તર જળવાઈ રહે છે.", "ปิดเสียงทั้งหมดและเปิดกลับ ระดับเสียงจะคงเดิม", "ಎಲ್ಲಾ ಧ್ವನಿಯನ್ನು ಮೌನಗೊಳಿಸಿ ಮತ್ತೆ ಚಾಲನೆ ಮಾಡುತ್ತದೆ. ವಾಲ್ಯೂಮ್ ಮಟ್ಟ ಉಳಿಯುತ್ತದೆ.", "", "", "", "", "အသံအားလုံးကို ပိတ်ပြီး ပြန်ဖွင့်ပေးသည်။ အသံအဆင့် မပြောင်းလဲပါ။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_night":      {"Dims every display to 20%. Press again to restore.", "Dimmt alle Displays auf 20 %. Erneut drücken stellt die Helligkeit wieder her.", "Tüm ekranları %20 parlaklığa düşürür. Tekrar basınca eski hâline döner.", "Bütün ekranları 20% parlaqlığa endirir. Yenidən basanda əvvəlki hala qayıdır.", "Reduce todas las pantallas al 20 %. Púlsalo de nuevo para restaurar.", "Réduit tous les écrans à 20 %. Appuyez à nouveau pour rétablir.", "Przyciemnia wszystkie ekrany do 20%. Naciśnij ponownie, aby przywrócić.", "Снижает яркость всех экранов до 20%. Повторное нажатие возвращает прежнюю.", "Reduz todos os monitores a 20%. Pressione de novo para restaurar.", "Riduce tutti gli schermi al 20%. Premi di nuovo per ripristinare.", "Dimt alle schermen tot 20%. Druk nogmaals om te herstellen.", "Reduce luminozitatea tuturor ecranelor la 20%. Apăsați din nou pentru a restabili.", "Minden kijelzőt 20%-ra halványít. Újabb megnyomásra visszaáll.", "Dämpar alla skärmar till 20 %. Tryck igen för att återställa.", "Ztlumí všechny displeje na 20 %. Dalším stisknutím obnovíte.", "Redueix totes les pantalles al 20 %. Prem de nou per restaurar.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "روشنایی همه نمایشگرها را به ۲۰٪ کاهش می‌دهد. با فشار دوباره بازمی‌گردد.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "将所有显示器调暗至 20%。再按一次即可恢复。", "सभी डिस्प्ले को 20% पर मंद करता है। दोबारा दबाने पर पहले जैसा हो जाता है।", "يخفض سطوع كل الشاشات إلى 20%. اضغط مرة أخرى للاستعادة.", "সব ডিসপ্লে ২০% এ কমায়। আবার চাপলে আগের অবস্থায় ফেরে।", "تمام ڈسپلے کو 20% پر مدھم کرتا ہے۔ دوبارہ دبانے پر پہلے جیسا ہو جاتا ہے۔", "Meredupkan semua layar ke 20%. Tekan lagi untuk memulihkan.", "Hupunguza mwangaza wa skrini zote hadi 20%. Bonyeza tena kurejesha.", "すべてのディスプレイを20%に暗くします。もう一度押すと元に戻ります。", "ਸਾਰੇ ਡਿਸਪਲੇ 20% 'ਤੇ ਮੱਧਮ ਕਰਦਾ ਹੈ। ਦੁਬਾਰਾ ਦਬਾਉਣ 'ਤੇ ਪਹਿਲਾਂ ਵਾਂਗ ਹੋ ਜਾਂਦਾ ਹੈ।", "सर्व डिस्प्ले 20% वर मंद करते. पुन्हा दाबल्यावर पूर्ववत होते.", "అన్ని డిస్‌ప్లేలను 20% కి మసకబారుస్తుంది. మళ్లీ నొక్కితే పునరుద్ధరిస్తుంది.", "Giảm độ sáng mọi màn hình xuống 20%. Nhấn lại để khôi phục.", "Ngredupake kabeh layar dadi 20%. Pencet maneh kanggo mbalekake.", "", "Ginagawang 20% ang liwanag ng lahat ng display. Pindutin muli para ibalik.", "모든 디스플레이를 20%로 어둡게 합니다. 다시 누르면 복원됩니다.", "அனைத்து காட்சிகளையும் 20% ஆக மங்கச் செய்கிறது. மீண்டும் அழுத்தினால் மீட்கும்.", "Yana rage hasken duk allo zuwa 20%. Sake dannawa yana dawo da shi.", "બધા ડિસ્પ્લેને 20% સુધી ઝાંખા કરે છે. ફરી દબાવતાં પાછા આવે છે.", "หรี่ทุกจอเหลือ 20% กดอีกครั้งเพื่อคืนค่า", "ಎಲ್ಲಾ ಡಿಸ್‌ಪ್ಲೇಗಳನ್ನು 20% ಗೆ ಮಂದಗೊಳಿಸುತ್ತದೆ. ಮತ್ತೆ ಒತ್ತಿದರೆ ಮರುಸ್ಥಾಪಿಸುತ್ತದೆ.", "", "", "", "", "ဖန်သားပြင်အားလုံးကို ၂၀% သို့ လျှော့ပေးသည်။ ထပ်နှိပ်လျှင် ပြန်ရောက်သည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_awake":      {"Stops your PC and screens from going to sleep.", "Verhindert, dass PC und Bildschirme in den Ruhezustand wechseln.", "Bilgisayarın ve ekranların uykuya geçmesini engeller.", "Kompüterin və ekranların yuxuya getməsinin qarşısını alır.", "Evita que el PC y las pantallas entren en suspensión.", "Empêche le PC et les écrans de se mettre en veille.", "Zapobiega usypianiu komputera i ekranów.", "Не даёт компьютеру и экранам уйти в спящий режим.", "Impede que o PC e as telas entrem em suspensão.", "Impedisce al PC e agli schermi di andare in sospensione.", "Voorkomt dat je pc en schermen in slaapstand gaan.", "Împiedică intrarea computerului și a ecranelor în repaus.", "Megakadályozza, hogy a számítógép és a képernyők alvó módba lépjenek.", "Hindrar datorn och skärmarna från att gå i viloläge.", "Zabrání přechodu počítače a obrazovek do režimu spánku.", "Evita que l'ordinador i les pantalles entrin en suspensió.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "از رفتن رایانه و صفحه‌ها به حالت خواب جلوگیری می‌کند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "防止电脑和屏幕进入睡眠。", "पीसी और स्क्रीन को स्लीप में जाने से रोकता है।", "يمنع الكمبيوتر والشاشات من الدخول في وضع السكون.", "পিসি ও স্ক্রিনকে ঘুমে যেতে দেয় না।", "پی سی اور اسکرین کو سلیپ میں جانے سے روکتا ہے۔", "Mencegah PC dan layar masuk ke mode tidur.", "Huzuia kompyuta na skrini kulala.", "PCと画面がスリープに入らないようにします。", "PC ਅਤੇ ਸਕ੍ਰੀਨ ਨੂੰ ਸਲੀਪ ਵਿੱਚ ਜਾਣ ਤੋਂ ਰੋਕਦਾ ਹੈ।", "पीसी आणि स्क्रीन स्लीपमध्ये जाण्यापासून रोखते.", "PC మరియు స్క్రీన్‌లు నిద్రలోకి వెళ్లకుండా ఆపుతుంది.", "Ngăn máy tính và màn hình chuyển sang chế độ ngủ.", "Nyegah PC lan layar mlebu mode turu.", "", "Pinipigilan ang PC at mga screen na mag-sleep.", "PC와 화면이 절전 모드로 들어가지 않게 합니다.", "கணினியும் திரைகளும் உறக்கத்திற்குச் செல்லாமல் தடுக்கிறது.", "Yana hana kwamfuta da allo yin barci.", "PC અને સ્ક્રીનને સ્લીપમાં જતા અટકાવે છે.", "ป้องกันไม่ให้พีซีและหน้าจอเข้าสู่โหมดสลีป", "PC ಮತ್ತು ಪರದೆಗಳು ನಿದ್ರೆಗೆ ಹೋಗುವುದನ್ನು ತಡೆಯುತ್ತದೆ.", "", "", "", "", "ကွန်ပျူတာနှင့် ဖန်သားပြင်များ အိပ်မသွားစေရန် တားဆီးသည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_screenoff":  {"Turns your monitors off. Move the mouse to wake them.", "Schaltet die Monitore sofort aus. Maus bewegen, um sie zu wecken.", "Monitörleri kapatır. Uyandırmak için fareyi oynatın.", "Monitorları söndürür. Oyatmaq üçün siçanı tərpədin.", "Apaga los monitores. Mueve el ratón para reactivarlos.", "Éteint les moniteurs. Bougez la souris pour les réveiller.", "Wyłącza monitory. Poruszaj myszą, aby je obudzić.", "Выключает мониторы. Пошевелите мышью, чтобы включить.", "Desliga os monitores. Mova o mouse para ativá-los.", "Spegne i monitor. Muovi il mouse per riattivarli.", "Schakelt je monitors uit. Beweeg de muis om ze te wekken.", "Oprește monitoarele. Mișcați mouse-ul pentru a le reactiva.", "Kikapcsolja a monitorokat. Az egér megmozdításával ébreszthetők fel.", "Stänger av bildskärmarna. Rör på musen för att väcka dem.", "Vypne monitory. Pohybem myši je probudíte.", "Apaga els monitors. Mou el ratolí per reactivar-los.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "مانیتورها را فوراً خاموش می‌کند. برای بیدار کردن ماوس را حرکت دهید.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "立即关闭显示器。移动鼠标即可唤醒。", "मॉनिटर तुरंत बंद करता है। जगाने के लिए माउस हिलाएँ।", "يطفئ الشاشات فوراً. حرّك الفأرة لإيقاظها.", "মনিটর বন্ধ করে। জাগাতে মাউস নাড়ান।", "مانیٹر فوراً بند کرتا ہے۔ جگانے کے لیے ماؤس ہلائیں۔", "Mematikan monitor. Gerakkan mouse untuk membangunkannya.", "Huzima vifuatilizi. Sogeza kipanya ili kuviamsha.", "モニターをすぐに消します。マウスを動かすと復帰します。", "ਮਾਨੀਟਰ ਤੁਰੰਤ ਬੰਦ ਕਰਦਾ ਹੈ। ਜਗਾਉਣ ਲਈ ਮਾਊਸ ਹਿਲਾਓ।", "मॉनिटर लगेच बंद करते. जागे करण्यासाठी माउस हलवा.", "మానిటర్లను వెంటనే ఆఫ్ చేస్తుంది. లేపడానికి మౌస్‌ను కదిలించండి.", "Tắt các màn hình ngay. Di chuyển chuột để đánh thức.", "Mateni monitor. Obahna mouse kanggo nangekake.", "", "Pinapatay ang mga monitor. Igalaw ang mouse para gisingin ang mga ito.", "모니터를 바로 끕니다. 마우스를 움직이면 다시 켜집니다.", "மானிட்டர்களை உடனே அணைக்கிறது. எழுப்ப சுட்டியை நகர்த்தவும்.", "Yana kashe na'urorin duba. Motsa linzamin kwamfuta don tashe su.", "મોનિટર તરત બંધ કરે છે. જગાડવા માઉસ હલાવો.", "ปิดจอภาพทันที ขยับเมาส์เพื่อปลุก", "ಮಾನಿಟರ್‌ಗಳನ್ನು ತಕ್ಷಣ ಆಫ್ ಮಾಡುತ್ತದೆ. ಎಬ್ಬಿಸಲು ಮೌಸ್ ಅಲುಗಾಡಿಸಿ.", "", "", "", "", "မော်နီတာများကို ချက်ချင်းပိတ်သည်။ ပြန်နှိုးရန် မောက်စ်ကို လှုပ်ပါ။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_theme":      {"Opens the list of five themes. Your choice is remembered.", "Öffnet die Liste mit fünf Designs. Deine Wahl wird gespeichert.", "Beş temanın listesini açar. Seçiminiz hatırlanır.", "Beş mövzunun siyahısını açır. Seçiminiz yadda saxlanılır.", "Abre la lista de cinco temas. Tu elección se recuerda.", "Ouvre la liste des cinq thèmes. Votre choix est mémorisé.", "Otwiera listę pięciu motywów. Twój wybór jest zapamiętywany.", "Открывает список из пяти тем. Ваш выбор запоминается.", "Abre a lista de cinco temas. Sua escolha fica salva.", "Apre l'elenco dei cinque temi. La tua scelta viene ricordata.", "Opent de lijst met vijf thema's. Je keuze wordt onthouden.", "Deschide lista celor cinci teme. Alegerea ta este reținută.", "Megnyitja az öt téma listáját. A választás megmarad.", "Öppnar listan med fem teman. Ditt val sparas.", "Otevře seznam pěti motivů. Vaše volba se zapamatuje.", "Obre la llista de cinc temes. La teva elecció es recorda.", "Besh mavzuli ro‘yxatni ochadi. Tanlovingiz eslab qolinadi.", "Бес тақырыптың тізімін ашады. Таңдауыңыз есте сақталады.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "فهرست پنج قالب را باز می‌کند. انتخاب شما ذخیره می‌شود.", "Lîsteya pênc tema vedike. Hilbijartina te tê bîranîn.", "Ανοίγει τη λίστα με τα πέντε θέματα. Η επιλογή σας αποθηκεύεται.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "打开五种主题的列表。您的选择会被记住。", "पाँच थीम की सूची खोलता है। आपकी पसंद याद रखी जाती है।", "يفتح قائمة السمات الخمس. يتم تذكر اختيارك.", "পাঁচটি থিমের তালিকা খোলে। আপনার পছন্দ মনে রাখা হয়।", "پانچ تھیمز کی فہرست کھولتا ہے۔ آپ کا انتخاب یاد رکھا جاتا ہے۔", "Membuka daftar lima tema. Pilihan Anda akan diingat.", "Hufungua orodha ya mandhari tano. Chaguo lako litakumbukwa.", "5つのテーマの一覧を開きます。選択は保存されます。", "ਪੰਜ ਥੀਮਾਂ ਦੀ ਸੂਚੀ ਖੋਲ੍ਹਦਾ ਹੈ। ਤੁਹਾਡੀ ਚੋਣ ਯਾਦ ਰੱਖੀ ਜਾਂਦੀ ਹੈ।", "पाच थीमची यादी उघडते. तुमची निवड लक्षात ठेवली जाते.", "ఐదు థీమ్‌ల జాబితాను తెరుస్తుంది. మీ ఎంపిక గుర్తుంచుకోబడుతుంది.", "Mở danh sách năm chủ đề. Lựa chọn của bạn sẽ được ghi nhớ.", "Mbukak dhaptar limang tema. Pilihanmu bakal diélingi.", "Membuka senarai lima tema. Pilihan anda akan diingati.", "Binubuksan ang listahan ng limang tema. Naaalala ang iyong pinili.", "다섯 가지 테마 목록을 엽니다. 선택한 테마는 기억됩니다.", "ஐந்து தீம்களின் பட்டியலைத் திறக்கிறது. உங்கள் தேர்வு நினைவில் வைக்கப்படும்.", "Yana buɗe jerin jigogi biyar. Zaɓinka zai tuna.", "પાંચ થીમની યાદી ખોલે છે. તમારી પસંદગી યાદ રાખવામાં આવે છે.", "เปิดรายการธีมทั้งห้า การเลือกของคุณจะถูกจดจำ", "ಐದು ಥೀಮ್‌ಗಳ ಪಟ್ಟಿಯನ್ನು ತೆರೆಯುತ್ತದೆ. ನಿಮ್ಮ ಆಯ್ಕೆ ನೆನಪಿಡಲಾಗುತ್ತದೆ.", "د پنځو څېرو لیست پرانیزي. ستاسو غوره توب ساتل کیږي.", "የአምስት ገጽታዎች ዝርዝር ይከፍታል። ምርጫዎ ይታወሳል።", "पाँच थीम के सूची खोलेला। राउर चुनाव याद राखल जाई।", "Ṣí àkójọ àwọn àṣà márùn-ún. A ó ranti yíyàn rẹ.", "အပြင်အဆင် ငါးမျိုး၏ စာရင်းကို ဖွင့်သည်။ သင်၏ရွေးချယ်မှုကို မှတ်ထားမည်။", "Muka daptar lima téma. Pilihan anjeun bakal diinget.", "Відкриває список із п'яти тем. Ваш вибір запам'ятовується.", "ପାଞ୍ଚଟି ଥିମ୍‌ର ତାଲିକା ଖୋଲେ। ଆପଣଙ୍କ ପସନ୍ଦ ମନେ ରଖାଯାଏ।", "അഞ്ച് തീമുകളുടെ പട്ടിക തുറക്കുന്നു. നിങ്ങളുടെ തിരഞ്ഞെടുപ്പ് ഓർമ്മിക്കപ്പെടും.", "Tarree mata-duree shan banu. Filannoon kee ni yaadama.", "पाँच थीमक सूची खोलैत अछि। अहाँक चयन याद राखल जाएत।", "पाँच थिमहरूको सूची खोल्छ। तपाईंको छनोट सम्झिइन्छ।", "Na-emeghe ndepụta ọdịdị ise. A na-echeta nhọrọ gị.", "پنجن ٿيمن جي فهرست کوليندو آهي. توهان جي چونڊ ياد رکجي ٿي.", "Mabuksan ang lista sa lima ka tema. Mamemorya ang imong pagpili.", "Ivula uhlu lwezindikimba ezinhlanu. Ukukhetha kwakho kuyakhunjulwa.", "Manokatra ny lisitry ny lohahevitra dimy. Voatahiry ny safidinao.", "Wuxuu furaa liiska mawduucyada shanta. Doorashadaada waa la xasuustaa.", "Ivula uluhlu lweempahla ezintlanu. Ukhetho lwakho luyakhunjulwa.", "Maak die lys van vyf temas oop. Jou keuse word onthou.", "තේමා පහේ ලැයිස්තුව විවෘත කරයි. ඔබේ තේරීම මතක තබා ගනී.", "បើកបញ្ជីនៃទ្រង់ទ្រាយទាំងប្រាំ។ ជម្រើសរបស់អ្នកនឹងត្រូវបានចងចាំ។", "", "", "", "", ""},
	"d_launch":     {"Starts Lumistar when you sign in to Windows.", "Startet Lumistar bei der Anmeldung bei Windows.", "Windows'ta oturum açtığınızda Lumistar'ı başlatır.", "Windows-a daxil olanda Lumistar-ı işə salır.", "Inicia Lumistar al iniciar sesión en Windows.", "Lance Lumistar à l'ouverture de session Windows.", "Uruchamia Lumistar po zalogowaniu do Windows.", "Запускает Lumistar при входе в Windows.", "Inicia o Lumistar quando você entra no Windows.", "Avvia Lumistar quando accedi a Windows.", "Start Lumistar wanneer je je aanmeldt bij Windows.", "Pornește Lumistar când vă conectați la Windows.", "Elindítja a Lumistart, amikor bejelentkezik a Windowsba.", "Startar Lumistar när du loggar in i Windows.", "Spustí Lumistar při přihlášení do Windows.", "Inicia Lumistar quan inicies la sessió a Windows.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "هنگام ورود به ویندوز، Lumistar را اجرا می‌کند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "登录 Windows 时启动 Lumistar。", "Windows में साइन इन करने पर Lumistar शुरू करता है।", "يشغّل Lumistar عند تسجيل الدخول إلى Windows.", "Windows-এ সাইন ইন করলে Lumistar চালু করে।", "Windows میں سائن اِن کرنے پر Lumistar شروع کرتا ہے۔", "Menjalankan Lumistar saat Anda masuk ke Windows.", "Huanzisha Lumistar unapoingia kwenye Windows.", "Windowsにサインインしたときに Lumistar を起動します。", "Windows ਵਿੱਚ ਸਾਈਨ ਇਨ ਕਰਨ 'ਤੇ Lumistar ਸ਼ੁਰੂ ਕਰਦਾ ਹੈ।", "Windows मध्ये साइन इन केल्यावर Lumistar सुरू करते.", "Windows లో సైన్ ఇన్ చేసినప్పుడు Lumistar ను ప్రారంభిస్తుంది.", "Khởi chạy Lumistar khi bạn đăng nhập Windows.", "Miwiti Lumistar nalika sampeyan mlebu Windows.", "", "Sinisimulan ang Lumistar kapag nag-sign in ka sa Windows.", "Windows에 로그인할 때 Lumistar를 시작합니다.", "Windows இல் உள்நுழையும்போது Lumistar ஐத் தொடங்குகிறது.", "Yana fara Lumistar lokacin da ka shiga Windows.", "Windows માં સાઇન ઇન કરતાં Lumistar શરૂ કરે છે.", "เริ่ม Lumistar เมื่อคุณลงชื่อเข้าใช้ Windows", "Windows ಗೆ ಸೈನ್ ಇನ್ ಆದಾಗ Lumistar ಪ್ರಾರಂಭಿಸುತ್ತದೆ.", "", "", "", "", "Windows သို့ ဝင်သောအခါ Lumistar ကို စတင်ပေးသည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_mic":        {"Mutes the microphone and sets its level to 0, or unmutes it and sets its level to 100. It starts muted. When Lumistar closes, the microphone is left unmuted at level 0.", "Schaltet das Mikrofon stumm oder wieder ein. Der Knopf wird rot, solange es stummgeschaltet ist.", "Mikrofonu sessize alır veya açar. Sessizdeyken düğme kırmızıya döner.", "Mikrofonu səssizləşdirir və ya açır. Səssiz olanda düymə qırmızı olur.", "Silencia o activa el micrófono. El botón se pone rojo mientras está silenciado.", "Coupe ou réactive le micro. Le bouton devient rouge lorsque le micro est coupé.", "Wycisza lub włącza mikrofon. Przycisk jest czerwony, gdy mikrofon jest wyciszony.", "Отключает или включает микрофон. Пока он отключён, кнопка становится красной.", "Silencia ou ativa o microfone. O botão fica vermelho enquanto o microfone está silenciado.", "Silenzia o riattiva il microfono. Il pulsante diventa rosso mentre è silenziato.", "Dempt of activeert de microfoon. De knop wordt rood zolang de microfoon gedempt is.", "Dezactivează sau activează microfonul. Butonul devine roșu cât timp este dezactivat.", "Elnémítja vagy visszakapcsolja a mikrofont. Némításkor a gomb piros.", "Tystar eller slår på mikrofonen. Knappen blir röd när den är tystad.", "Ztlumí nebo zapne mikrofon. Když je ztlumený, tlačítko je červené.", "Silencia o activa el micròfon. El botó es torna vermell mentre està silenciat.", "Mikrofonni o‘chiradi yoki yoqadi. O‘chirilganda tugma qizil bo‘ladi.", "Микрофонды өшіреді немесе қосады. Өшірулі кезде түйме қызыл болады.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "میکروفون را بی‌صدا یا فعال می‌کند. هنگام بی‌صدا بودن، دکمه قرمز می‌شود.", "Mîkrofonê bêdeng dike an vedike. Dema bêdeng e, bişkok sor dibe.", "Σιγάζει ή ενεργοποιεί το μικρόφωνο. Το κουμπί γίνεται κόκκινο όσο είναι σε σίγαση.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "静音或取消静音麦克风。静音时按钮会变成红色。", "माइक्रोफ़ोन को म्यूट या अनम्यूट करता है। म्यूट होने पर बटन लाल हो जाता है।", "يكتم الميكروفون أو يعيده. يتحول الزر إلى الأحمر أثناء الكتم.", "মাইক্রোফোন মিউট বা আনমিউট করে। মিউট থাকলে বোতাম লাল হয়।", "مائیک کو خاموش یا بحال کرتا ہے۔ خاموش ہونے پر بٹن سرخ ہو جاتا ہے۔", "Membisukan atau mengaktifkan mikrofon. Tombol menjadi merah saat dibisukan.", "Hunyamazisha au hurudisha maikrofoni. Kitufe huwa chekundu wakati kimenyamazishwa.", "マイクをミュートまたは解除します。ミュート中はボタンが赤くなります。", "ਮਾਈਕ੍ਰੋਫ਼ੋਨ ਨੂੰ ਮਿਊਟ ਜਾਂ ਅਨਮਿਊਟ ਕਰਦਾ ਹੈ। ਮਿਊਟ ਹੋਣ 'ਤੇ ਬਟਨ ਲਾਲ ਹੋ ਜਾਂਦਾ ਹੈ।", "मायक्रोफोन म्यूट किंवा अनम्यूट करते. म्यूट असताना बटण लाल होते.", "మైక్రోఫోన్‌ను మ్యూట్ లేదా అన్‌మ్యూట్ చేస్తుంది. మ్యూట్‌లో బటన్ ఎరుపు అవుతుంది.", "Tắt hoặc bật micro. Nút chuyển sang màu đỏ khi đang tắt tiếng.", "Mateni utawa nguripake mikropon. Tombol dadi abang nalika dibisukan.", "Membisukan atau mengaktifkan mikrofon. Butang bertukar merah semasa dibisukan.", "Ini-mute o ina-unmute ang mikropono. Nagiging pula ang button kapag naka-mute.", "마이크를 음소거하거나 해제합니다. 음소거 중에는 버튼이 빨갛게 표시됩니다.", "மைக்ரோஃபோனை ஒலியடக்கு அல்லது இயக்கு. ஒலியடக்கப்பட்டால் பொத்தான் சிவப்பாகும்.", "Yana rufe ko buɗe makirufo. Maɓallin yana zama ja yayin da aka rufe shi.", "માઇક્રોફોનને મ્યૂટ અથવા અનમ્યૂટ કરે છે. મ્યૂટ હોય ત્યારે બટન લાલ થાય છે.", "ปิดหรือเปิดเสียงไมโครโฟน ปุ่มจะเป็นสีแดงขณะปิดเสียง", "ಮೈಕ್ರೊಫೋನ್ ಮ್ಯೂಟ್ ಅಥವಾ ಅನ್‌ಮ್ಯೂಟ್ ಮಾಡುತ್ತದೆ. ಮ್ಯೂಟ್ ಆಗಿದ್ದಾಗ ಬಟನ್ ಕೆಂಪಾಗುತ್ತದೆ.", "مایکروفون بې‌غږه یا غږیز کوي. کله چې بې‌غږه وي، تڼی سور کیږي.", "ማይክሮፎኑን ድምፅ ያጠፋል ወይም ያበራል። ድምፅ ሲጠፋ ቁልፉ ቀይ ይሆናል።", "माइक्रोफोन म्यूट या अनम्यूट करेला। म्यूट रहला पर बटन लाल हो जाला।", "Ó dákẹ́ tàbí ó ṣí gbohùngbohùn. Bọ́tìnì náà á di pupa nígbà tí ó bá dákẹ́.", "မိုက်ခရိုဖုန်းကို အသံတိတ်ခြင်း သို့မဟုတ် ပြန်ဖွင့်ခြင်း ပြုလုပ်သည်။ အသံတိတ်နေစဉ် ခလုတ်သည် အနီရောင် ဖြစ်သည်။", "Muka atawa muka deui mikrofon. Tombol janten beureum nalika dibisukeun.", "Вимикає або вмикає мікрофон. Поки він вимкнений, кнопка стає червоною.", "ମାଇକ୍ରୋଫୋନ୍ ମ୍ୟୁଟ୍ କିମ୍ବା ଅନ୍‌ମ୍ୟୁଟ୍ କରେ। ମ୍ୟୁଟ୍ ଥିବାବେଳେ ବଟନ୍ ଲାଲ ହୁଏ।", "മൈക്രോഫോൺ മ്യൂട്ട് അല്ലെങ്കിൽ അൺമ്യൂട്ട് ചെയ്യുന്നു. മ്യൂട്ട് ആയിരിക്കുമ്പോൾ ബട്ടൺ ചുവപ്പാകുന്നു.", "Maaykiroofoonii dhowwa ykn banaa. Yeroo dhowwamu cuqaasni diimaa ta'a.", "माइक्रोफोन म्यूट वा अनम्यूट करैत अछि। म्यूट रहलापर बटन लाल भ' जाइत अछि।", "माइक्रोफोन म्युट वा अनम्युट गर्छ। म्युट हुँदा बटन रातो हुन्छ।", "Na-emechi ma ọ bụ na-emeghe maikrofon. Bọtịnụ na-acha uhie mgbe emechiri ya.", "مائڪروفون کي ميوٽ يا اڻ-ميوٽ ڪري ٿو. ميوٽ ٿيڻ وقت بٽڻ ڳاڙهو ٿي وڃي ٿو.", "Mo-mute o mo-unmute sa mikropono. Mopula ang buton kung naka-mute.", "Ivala noma ivula imakrofoni. Inkinobho iba bomvu lapho ithulisiwe.", "Manakana na manokatra ny mikrôfôna. Mena ny bokotra rehefa mangina.", "Wuxuu xidhaa ama furaa makarafoonka. Badhanku wuu casaan noqdaa marka uu aamusan yahay.", "Ithulisa okanye ivule imakrofoni. Iqhosha liba bomvu xa ithuliswe.", "Demp of aktiveer die mikrofoon. Die knoppie word rooi terwyl dit gedemp is.", "මයික්‍රොෆෝනය නිහඬ කරයි හෝ නිහඬතාව ඉවත් කරයි. නිහඬ වන විට බොත්තම රතු වේ.", "បិទ ឬបើកសំឡេងមីក្រូហ្វូន។ ប៊ូតុងក្លាយជាពណ៌ក្រហមពេលបិទសំឡេង។", "", "", "", "", ""},
	"d_lock":       {"Locks your PC straight away, like pressing Win + L.", "Sperrt den PC sofort, wie mit Win + L.", "Bilgisayarı hemen kilitler, Win + L gibi.", "Kompüteri dərhal kilidləyir, Win + L kimi.", "Bloquea el PC al instante, como Win + L.", "Verrouille le PC immédiatement, comme Win + L.", "Natychmiast blokuje komputer, jak Win + L.", "Мгновенно блокирует компьютер, как Win + L.", "Bloqueia o PC na hora, como Win + L.", "Blocca subito il PC, come Win + L.", "Vergrendelt je pc direct, zoals Win + L.", "Blochează imediat computerul, ca la Win + L.", "Azonnal zárolja a számítógépet, mint a Win + L.", "Låser datorn direkt, som Win + L.", "Okamžitě zamkne počítač, stejně jako Win + L.", "Bloqueja l'ordinador a l'instant, com Win + L.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "رایانه را فوراً قفل می‌کند، مثل Win + L.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "立即锁定电脑，等同于 Win + L。", "पीसी को तुरंत लॉक करता है, Win + L की तरह।", "يقفل الكمبيوتر فوراً، مثل Win + L.", "পিসি সঙ্গে সঙ্গে লক করে, Win + L এর মতো।", "پی سی کو فوراً لاک کرتا ہے، Win + L کی طرح۔", "Langsung mengunci PC, seperti Win + L.", "Hufunga kompyuta mara moja, kama Win + L.", "PCをすぐにロックします。Win + L と同じです。", "PC ਨੂੰ ਤੁਰੰਤ ਲਾਕ ਕਰਦਾ ਹੈ, Win + L ਵਾਂਗ।", "पीसी लगेच लॉक करते, Win + L प्रमाणे.", "PC ని వెంటనే లాక్ చేస్తుంది, Win + L లాగా.", "Khóa máy ngay lập tức, giống Win + L.", "Langsung ngunci PC, kaya Win + L.", "", "Agad na nila-lock ang PC, tulad ng Win + L.", "Win + L처럼 PC를 즉시 잠급니다.", "கணினியை உடனே பூட்டுகிறது, Win + L போல.", "Yana kulle kwamfuta nan take, kamar Win + L.", "PC ને તરત લૉક કરે છે, Win + L ની જેમ.", "ล็อกพีซีทันที เหมือนกด Win + L", "PC ಅನ್ನು ತಕ್ಷಣ ಲಾಕ್ ಮಾಡುತ್ತದೆ, Win + L ನಂತೆ.", "", "", "", "", "ကွန်ပျူတာကို ချက်ချင်း လော့ခ်ချသည်၊ Win + L ကဲ့သို့။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_languages":  {"Opens the language list. Choose from 96 languages.", "Öffnet die Sprachliste. Wählen Sie aus 96 Sprachen.", "Dil listesini açar. 96 dil arasından seçin.", "Dil siyahısını açır. 96 dil arasından seçin.", "Abre la lista de idiomas. Elige entre 96 idiomas.", "Ouvre la liste des langues. Choisissez parmi 96 langues.", "Otwiera listę języków. Wybierz spośród 96 języków.", "Открывает список языков. Доступно 96 языка.", "Abre a lista de idiomas. Escolha entre 96 idiomas.", "Apre l'elenco delle lingue. Scegli tra 96 lingue.", "Opent de lijst met talen. Kies uit 96 talen.", "Deschide lista de limbi. Alegeți dintre 96 de limbi.", "Megnyitja a nyelvek listáját. Válasszon 96 nyelv közül.", "Öppnar språklistan. Välj bland 96 språk.", "Otevře seznam jazyků. Vyberte z 96 jazyků.", "Obre la llista d'idiomes. Tria entre 96 idiomes.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "فهرست زبان‌ها را باز می‌کند. از میان ۹۶ زبان انتخاب کنید.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "打开语言列表。可从 96 种语言中选择。", "भाषाओं की सूची खोलता है। 96 भाषाओं में से चुनें।", "يفتح قائمة اللغات. اختر من بين 96 لغة.", "ভাষার তালিকা খোলে। ৯৬টি ভাষা থেকে বেছে নিন।", "زبانوں کی فہرست کھولتا ہے۔ 96 زبانوں میں سے چنیں۔", "Membuka daftar bahasa. Pilih dari 96 bahasa.", "Hufungua orodha ya lugha. Chagua kati ya lugha 96.", "言語の一覧を開きます。96言語から選べます。", "ਭਾਸ਼ਾਵਾਂ ਦੀ ਸੂਚੀ ਖੋਲ੍ਹਦਾ ਹੈ। 96 ਭਾਸ਼ਾਵਾਂ ਵਿੱਚੋਂ ਚੁਣੋ।", "भाषांची यादी उघडते. 96 भाषांमधून निवडा.", "భాషల జాబితాను తెరుస్తుంది. 96 భాషల నుండి ఎంచుకోండి.", "Mở danh sách ngôn ngữ. Chọn trong 96 ngôn ngữ.", "Mbukak dhaftar basa. Pilih saka 96 basa.", "", "Binubuksan ang listahan ng mga wika. Pumili mula sa 96 wika.", "언어 목록을 엽니다. 96개 언어 중에서 선택하세요.", "மொழிகளின் பட்டியலைத் திறக்கிறது. 96 மொழிகளில் இருந்து தேர்ந்தெடுக்கவும்.", "Yana buɗe jerin harsuna. Zaɓi daga harsuna 96.", "ભાષાઓની યાદી ખોલે છે. 96 ભાષાઓમાંથી પસંદ કરો.", "เปิดรายการภาษา เลือกได้จาก 96 ภาษา", "ಭಾಷೆಗಳ ಪಟ್ಟಿಯನ್ನು ತೆರೆಯುತ್ತದೆ. 96 ಭಾಷೆಗಳಿಂದ ಆರಿಸಿ.", "", "", "", "", "ဘာသာစကားစာရင်းကို ဖွင့်သည်။ ဘာသာစကား ၉၆ ခုမှ ရွေးပါ။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_quit":       {"Closes Lumistar and removes its tray icon.", "Beendet Lumistar und entfernt das Symbol aus dem Infobereich.", "Lumistar'ı kapatır ve tepsi simgesini kaldırır.", "Lumistar-ı bağlayır və tepsi işarəsini silir.", "Cierra Lumistar y quita su icono de la bandeja.", "Ferme Lumistar et retire son icône de la zone de notification.", "Zamyka Lumistar i usuwa jego ikonę z obszaru powiadomień.", "Закрывает Lumistar и удаляет его значок из трея.", "Fecha o Lumistar e remove o ícone da bandeja.", "Chiude Lumistar e rimuove l'icona dall'area di notifica.", "Sluit Lumistar en verwijdert het pictogram uit het systeemvak.", "Închide Lumistar și elimină pictograma din zona de notificare.", "Bezárja a Lumistart, és eltávolítja a tálcaikont.", "Stänger Lumistar och tar bort ikonen från aktivitetsfältet.", "Ukončí Lumistar a odstraní ikonu z oznamovací oblasti.", "Tanca Lumistar i elimina la seva icona de la safata.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "Lumistar را می‌بندد و نماد سینی را حذف می‌کند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "关闭 Lumistar 并移除托盘图标。", "Lumistar बंद करता है और ट्रे आइकन हटा देता है।", "يغلق Lumistar ويزيل أيقونته من علبة النظام.", "Lumistar বন্ধ করে এবং ট্রে আইকন সরিয়ে দেয়।", "Lumistar بند کرتا ہے اور ٹرے آئیکن ہٹا دیتا ہے۔", "Menutup Lumistar dan menghapus ikonnya dari baki.", "Hufunga Lumistar na kuondoa aikoni yake kwenye trei.", "Lumistarを終了し、トレイアイコンを削除します。", "Lumistar ਬੰਦ ਕਰਦਾ ਹੈ ਅਤੇ ਟ੍ਰੇ ਆਈਕਨ ਹਟਾ ਦਿੰਦਾ ਹੈ।", "Lumistar बंद करते आणि ट्रे आयकॉन काढून टाकते.", "Lumistar ను మూసివేసి ట్రే ఐకాన్‌ను తొలగిస్తుంది.", "Đóng Lumistar và gỡ biểu tượng khỏi khay.", "Nutup Lumistar lan mbusak ikoné saka baki.", "", "Isinasara ang Lumistar at inaalis ang icon nito sa tray.", "Lumistar를 종료하고 트레이 아이콘을 제거합니다.", "Lumistar ஐ மூடி ட்ரே ஐகானை அகற்றுகிறது.", "Yana rufe Lumistar kuma yana cire alamarsa daga tire.", "Lumistar બંધ કરે છે અને ટ્રે આઇકન દૂર કરે છે.", "ปิด Lumistar และลบไอคอนในเทรย์", "Lumistar ಮುಚ್ಚಿ ಟ್ರೇ ಐಕಾನ್ ತೆಗೆದುಹಾಕುತ್ತದೆ.", "", "", "", "", "Lumistar ကို ပိတ်ပြီး tray အိုင်ကွန်ကို ဖယ်ရှားသည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"nextpage":     {"Next Page", "Nächste Seite", "Sonraki Sayfa", "Növbəti səhifə", "Página siguiente", "Page suivante", "Następna strona", "Следующая страница", "Próxima página", "Pagina successiva", "Volgende pagina", "Pagina următoare", "Következő oldal", "Nästa sida", "Další stránka", "Pàgina següent", "Keyingi sahifa", "Келесі бет", "كېيىنكى بەت", "Indiki sahypa", "Кийинки бет", "Киләсе бит", "Киләһе бит", "Тепӗр страница", "صفحه بعد", "Keyingi bet", "Soñki saife", "Kelgen bet", "", "Келеси бет", "", "Sonraki sayfa", "صفحه بعد", "Rûpela paşîn", "Επόμενη σελίδα", "صفحه بعدی", "Саҳифаи оянда", "Հաջորդ էջ", "پەڕەی دواتر", "შემდეგი გვერდი", "Rupelo bınan", "", "", "", "", "", "", "", "", "下一页", "अगला पृष्ठ", "الصفحة التالية", "পরবর্তী পৃষ্ঠা", "اگلا صفحہ", "Halaman berikutnya", "Ukurasa unaofuata", "次のページ", "ਅਗਲਾ ਪੰਨਾ", "पुढील पृष्ठ", "తదుపరి పేజీ", "Trang sau", "Kaca sabanjure", "Halaman seterusnya", "Susunod na pahina", "다음 페이지", "அடுத்த பக்கம்", "Shafi na gaba", "આગલું પૃષ્ઠ", "หน้าถัดไป", "ಮುಂದಿನ ಪುಟ", "بله پاڼه", "ቀጣይ ገጽ", "", "Ojú-ìwé tó kàn", "နောက်စာမျက်နှာ", "", "Наступна сторінка", "", "അടുത്ത പേജ്", "", "", "अर्को पृष्ठ", "Ibe na-esote", "", "", "Ikhasi elilandelayo", "", "Bogga xiga", "Iphepha elilandelayo", "Volgende bladsy", "ඊළඟ පිටුව", "ទំព័របន្ទាប់", "עמוד הבא", "Следваща страница", "Следећа страница", "Næste side", ""},
	"prevpage":     {"Previous Page", "Vorherige Seite", "Önceki Sayfa", "Əvvəlki səhifə", "Página anterior", "Page précédente", "Poprzednia strona", "Предыдущая страница", "Página anterior", "Pagina precedente", "Vorige pagina", "Pagina anterioară", "Előző oldal", "Föregående sida", "Předchozí stránka", "Pàgina anterior", "Oldingi sahifa", "Алдыңғы бет", "ئالدىنقى بەت", "Öňki sahypa", "Мурунку бет", "Алдагы бит", "Алдағы бит", "Вырӑнти страница", "صفحه قبل", "Aldıńǵı bet", "Evelki saife", "Aldagı bet", "", "Алдагъы бет", "", "Evvelki sayfa", "صفحه قبل", "Rûpela berê", "Προηγούμενη σελίδα", "صفحه قبلی", "Саҳифаи гузашта", "Նախորդ էջ", "پەڕەی پێشوو", "წინა გვერდი", "Rupelo verên", "", "", "", "", "", "", "", "", "上一页", "पिछला पृष्ठ", "الصفحة السابقة", "আগের পৃষ্ঠা", "پچھلا صفحہ", "Halaman sebelumnya", "Ukurasa uliotangulia", "前のページ", "ਪਿਛਲਾ ਪੰਨਾ", "मागील पृष्ठ", "మునుపటి పేజీ", "Trang trước", "Kaca sadurunge", "Halaman sebelumnya", "Nakaraang pahina", "이전 페이지", "முந்தைய பக்கம்", "Shafi na baya", "પાછલું પૃષ્ઠ", "หน้าก่อนหน้า", "ಹಿಂದಿನ ಪುಟ", "تېره پاڼه", "ቀዳሚ ገጽ", "", "Ojú-ìwé tó ṣáájú", "ယခင်စာမျက်နှာ", "", "Попередня сторінка", "", "മുൻ പേജ്", "", "", "अघिल्लो पृष्ठ", "Ibe gara aga", "", "", "Ikhasi elidlule", "", "Bogga hore", "Iphepha langaphambili", "Vorige bladsy", "පෙර පිටුව", "ទំព័រមុន", "עמוד קודם", "Предишна страница", "Претходна страница", "Forrige side", ""},
	"help":         {"Help", "Hilfe", "Yardım", "Kömək", "Ayuda", "Aide", "Pomoc", "Справка", "Ajuda", "Aiuto", "Help", "Ajutor", "Súgó", "Hjälp", "Nápověda", "Ajuda", "Yordam", "Анықтама", "ياردەم", "Kömek", "Жардам", "Ярдәм", "Ярҙам", "Пулăшу", "راهنما", "Járdem", "Yardım", "Kömek", "", "Ярдам", "", "Yardım", "راهنما", "Alîkarî", "Βοήθεια", "راهنما", "Кумак", "Օգնություն", "یارمەتی", "დახმარება", "Alıkarı", "", "", "", "", "", "", "", "", "帮助", "सहायता", "مساعدة", "সাহায্য", "مدد", "Bantuan", "Msaada", "ヘルプ", "ਮਦਦ", "मदत", "సహాయం", "Trợ giúp", "Pitulung", "Bantuan", "Tulong", "도움말", "உதவி", "Taimako", "મદદ", "ช่วยเหลือ", "ಸಹಾಯ", "مرسته", "እገዛ", "", "Ìrànlọ́wọ́", "အကူအညီ", "", "Довідка", "", "സഹായം", "", "", "मद्दत", "Enyemaka", "", "", "Usizo", "", "Caawimo", "Uncedo", "Hulp", "උදවු", "ជំនួយ", "עזרה", "Помощ", "Помоћ", "Hjælp", ""},
	"d_sound":      {"Opens the Windows Sound settings.", "Öffnet die Windows-Soundeinstellungen.", "Windows Ses ayarlarını açar.", "Windows Səs ayarlarını açır.", "Abre la configuración de sonido de Windows.", "Ouvre les paramètres audio de Windows.", "Otwiera ustawienia dźwięku systemu Windows.", "Открывает параметры звука Windows.", "Abre as configurações de Som do Windows.", "Apre le impostazioni audio di Windows.", "Opent de Windows-geluidsinstellingen.", "Deschide setările Windows pentru Sunet.", "Megnyitja a Windows Hang beállításait.", "Öppnar Windows ljudinställningar.", "Otevře nastavení Zvuku ve Windows.", "Obre la configuració de So de Windows.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "تنظیمات صدای ویندوز را باز می‌کند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "打开 Windows 声音设置。", "Windows साउंड सेटिंग खोलता है।", "يفتح إعدادات الصوت في Windows.", "Windows সাউন্ড সেটিংস খোলে।", "Windows ساؤنڈ سیٹنگز کھولتا ہے۔", "Membuka pengaturan Suara Windows.", "Hufungua mipangilio ya Sauti ya Windows.", "Windowsのサウンド設定を開きます。", "Windows ਸਾਊਂਡ ਸੈਟਿੰਗਾਂ ਖੋਲ੍ਹਦਾ ਹੈ।", "Windows साउंड सेटिंग्ज उघडते.", "Windows సౌండ్ సెట్టింగ్‌లను తెరుస్తుంది.", "Mở cài đặt Âm thanh của Windows.", "Mbukak setelan Swara Windows.", "", "Binubuksan ang mga setting ng Sound ng Windows.", "Windows 소리 설정을 엽니다.", "Windows ஒலி அமைப்புகளைத் திறக்கிறது.", "Yana buɗe saitunan Sauti na Windows.", "Windows સાઉન્ડ સેટિંગ્સ ખોલે છે.", "เปิดการตั้งค่าเสียงของ Windows", "Windows ಸೌಂಡ್ ಸೆಟ್ಟಿಂಗ್‌ಗಳನ್ನು ತೆರೆಯುತ್ತದೆ.", "", "", "", "", "Windows အသံဆက်တင်များကို ဖွင့်သည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"d_snip":       {"Starts the Windows screenshot tool (Win + Shift + S).", "Startet das Windows-Screenshot-Tool (Win + Umschalt + S).", "Windows ekran görüntüsü aracını (Win + Shift + S) başlatır.", "Windows ekran görüntüsü alətini (Win + Shift + S) işə salır.", "Inicia la herramienta de capturas de Windows (Win + Mayús + S).", "Lance l'outil de capture d'écran de Windows (Win + Maj + S).", "Uruchamia narzędzie do zrzutów ekranu systemu Windows (Win + Shift + S).", "Запускает средство создания снимков экрана Windows (Win + Shift + S).", "Inicia a ferramenta de captura de tela do Windows (Win + Shift + S).", "Avvia lo strumento di cattura di Windows (Win + Maiusc + S).", "Start de Windows-schermopnametool (Win + Shift + S).", "Pornește instrumentul de capturi de ecran Windows (Win + Shift + S).", "Elindítja a Windows képernyőkép-eszközt (Win + Shift + S).", "Startar Windows skärmklippverktyg (Win + Skift + S).", "Spustí nástroj pro snímání obrazovky ve Windows (Win + Shift + S).", "Inicia l'eina de captures de pantalla de Windows (Win + Maj + S).", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "ابزار عکس‌برداری از صفحه ویندوز (Win + Shift + S) را اجرا می‌کند.", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "启动 Windows 截图工具 (Win + Shift + S)。", "Windows स्क्रीनशॉट टूल (Win + Shift + S) शुरू करता है।", "يشغّل أداة لقطة الشاشة في Windows (Win + Shift + S).", "Windows স্ক্রিনশট টুল (Win + Shift + S) চালু করে।", "Windows اسکرین شاٹ ٹول (Win + Shift + S) شروع کرتا ہے۔", "Menjalankan alat tangkapan layar Windows (Win + Shift + S).", "Huanzisha zana ya picha ya skrini ya Windows (Win + Shift + S).", "Windowsのスクリーンショットツール（Win + Shift + S）を起動します。", "Windows ਸਕ੍ਰੀਨਸ਼ਾਟ ਟੂਲ (Win + Shift + S) ਸ਼ੁਰੂ ਕਰਦਾ ਹੈ।", "Windows स्क्रीनशॉट टूल (Win + Shift + S) सुरू करते.", "Windows స్క్రీన్‌షాట్ టూల్ (Win + Shift + S) ను ప్రారంభిస్తుంది.", "Khởi động công cụ chụp màn hình của Windows (Win + Shift + S).", "Miwiti piranti tangkapan layar Windows (Win + Shift + S).", "", "Sinisimulan ang screenshot tool ng Windows (Win + Shift + S).", "Windows 화면 캡처 도구(Win + Shift + S)를 시작합니다.", "Windows ஸ்கிரீன்ஷாட் கருவியை (Win + Shift + S) தொடங்குகிறது.", "Yana fara kayan aikin ɗaukar hoton allo na Windows (Win + Shift + S).", "Windows સ્ક્રીનશોટ ટૂલ (Win + Shift + S) શરૂ કરે છે.", "เริ่มเครื่องมือจับภาพหน้าจอของ Windows (Win + Shift + S)", "Windows ಸ್ಕ್ರೀನ್‌ಶಾಟ್ ಟೂಲ್ (Win + Shift + S) ಆರಂಭಿಸುತ್ತದೆ.", "", "", "", "", "Windows ဖန်သားပြင်ဓာတ်ပုံရိုက်ကိရိယာ (Win + Shift + S) ကို စတင်သည်။", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", ""},
	"themes":       {"Themes", "Designs", "Temalar", "Mövzular", "Temas", "Thèmes", "Motywy", "Темы", "Temas", "Temi", "Thema's", "Teme", "Témák", "Teman", "Motivy", "Temes", "Mavzular", "Тақырыптар", "تېمىلار", "Temalar", "Темалар", "Темалар", "Темалар", "Темăсем", "قالب‌ها", "Temalar", "Temalar", "Temalar", "", "Темалар", "", "Temalar", "قالب‌ها", "Tema", "Θέματα", "تم‌ها", "Мавзӯъҳо", "Թեմաներ", "تێمەکان", "თემები", "Tema", "", "", "", "", "", "", "", "", "主题", "थीम", "السمات", "থিম", "تھیمز", "Tema", "Mandhari", "テーマ", "ਥੀਮ", "थीम", "థీమ్‌లు", "Chủ đề", "Tema", "Tema", "Mga tema", "테마", "தீம்கள்", "Jigogi", "થીમ", "ธีม", "ಥೀಮ್‌ಗಳು", "څېرې", "ገጽታዎች", "थीम", "Àwọn àṣà", "အပြင်အဆင်", "Téma", "Теми", "ଥିମ୍", "തീമുകൾ", "Mata-duree", "थीम", "थिमहरू", "Ọdịdị", "ٿيما", "Mga tema", "Izindikimba", "Lohahevitra", "Mawduucyada", "Iimpahla", "Temas", "තේමා", "ទ្រង់ទ្រាយ", "ערכות נושא", "Теми", "Теме", "Temaer", ""},
}

func selectLang(id string) {
	i, err := strconv.Atoi(id[1:])
	if err != nil || i < 0 || i >= len(langs) {
		return
	}
	mu.Lock()
	settingsMu.Lock()
	lang = i // the language page stays open until Esc, a click elsewhere or Back
	settingsMu.Unlock()
	mu.Unlock()
	saveSettings()
	relayout()
}

// ---------------------------------------------------------------- microphone and lock

var pLockWS = user32.NewProc("LockWorkStation")

func getMic() (muted, ok bool) {
	audioDoFlow(1, func(ep uintptr) {
		var m int32
		if int32(vcall(ep, 15, ptr(&m))) >= 0 {
			muted, ok = m != 0, true
		}
	})
	return
}

func lockPC() {
	hidePanel()
	call(pLockWS)
}

// ---------------------------------------------------------------- icons (microphone, GitHub, Claude) and links

//go:embed gh_white.raw
var ghWhiteRaw []byte

//go:embed gh_dark.raw
var ghDarkRaw []byte

//go:embed claude.raw
var claudeRaw []byte

const (
	repoURL   = "https://github.com/fuwifur/lumistar-tray"
	claudeURL = "https://claude.ai"
)

var (
	ghWhiteImg, ghDarkImg, claudeImg uintptr
	pGdipPolyF                       = gdiplus.NewProc("GdipFillPolygon")
)

// stroke is a line style. Strokes are drawn as filled outlines from internal/geom.
type stroke struct {
	brush uintptr
	hw    float64 // half the line width, in pixels
}

func (p *painter) pen(col uint32, width float64) stroke {
	return stroke{brush: p.brush(col), hw: width / 2}
}

// fillPolygon fills a polygon. GDI+ reads the float points from memory.
func (p *painter) fillPolygon(brush uintptr, pts []geom.Point) {
	if len(pts) < 3 {
		return
	}
	call(pGdipPolyF, p.g, brush, ptr(&pts[0]), uintptr(len(pts)), 0)
}

func (p *painter) arc(s stroke, x, y, w, h int, start, sweep float64) {
	p.fillPolygon(s.brush, geom.ArcBand(float64(x)+float64(w)/2, float64(y)+float64(h)/2,
		float64(w)/2, float64(h)/2, s.hw, start, sweep))
}

func (p *painter) line(s stroke, x1, y1, x2, y2 int) {
	p.fillPolygon(s.brush, geom.LineBand(float64(x1), float64(y1), float64(x2), float64(y2), s.hw))
	p.fillPolygon(s.brush, geom.Circle(float64(x1), float64(y1), s.hw, 12))
	p.fillPolygon(s.brush, geom.Circle(float64(x2), float64(y2), s.hw, 12))
}

// outlinePoly draws the outline of a closed polygon.
func (p *painter) outlinePoly(s stroke, pts []point) {
	for i := range pts {
		j := (i + 1) % len(pts)
		p.line(s, int(pts[i].x), int(pts[i].y), int(pts[j].x), int(pts[j].y))
	}
}

// mic draws a hollow outline microphone; when muted a line crosses it.
func (p *painter) mic(r rect, col uint32, muted bool) {
	pen := p.pen(col, 1.0*float64(scale)/100)
	cx, cy := int(r.l+r.r)/2, int(r.t+r.b)/2
	w, h := px(7), px(11)
	top := cy - px(8)
	x0 := cx - w/2
	p.arc(pen, x0, top, w, w, 180, 180)
	p.arc(pen, x0, top+h-w, w, w, 0, 180)
	p.line(pen, x0, top+w/2, x0, top+h-w/2)
	p.line(pen, x0+w, top+w/2, x0+w, top+h-w/2)
	uw := px(11)
	p.arc(pen, cx-uw/2, top+px(3), uw, px(10), 0, 180)
	p.line(pen, cx, top+px(13), cx, top+px(16))
	p.line(pen, cx-px(3), top+px(16), cx+px(3), top+px(16))
	if muted {
		p.line(pen, cx+px(7), cy-px(8), cx-px(7), cy+px(8)) // top right to bottom left
	}
}

// icon draws the picture on an icon button: 1 microphone, 2 GitHub, 3 Claude, and the hollow outlined symbols
// 6 speaker, 7 gear, 11 screenshot.
// bg is the color of the button behind the picture.
// icon draws the symbol or small picture of a button on the color bg.
func (p *painter) icon(it item, pal palette, bg uint32) {
	cx, cy := int(it.r.l+it.r.r)/2, int(it.r.t+it.r.b)/2
	col := uint32(0xffffff)
	if contrast(col, bg) < 3 { // a pale button: white would not be seen
		col = pal.text
		if contrast(col, bg) < 3 {
			col = pal.onText
		}
	}
	switch it.icon {
	case 1:
		p.mic(it.r, col, it.on)
	case 2, 3:
		img := claudeImg
		if it.icon == 2 {
			img = ghWhiteImg
			if col != 0xffffff {
				img = ghDarkImg
			}
		}
		sz := px(18)
		call(pGdipInterp, p.g, 7)
		call(pGdipDrawImg, p.g, img, iu(cx-sz/2), iu(cy-sz/2), uintptr(sz), uintptr(sz))
	default:
		if it.icon >= 4 {
			p.outline(it.icon, cx, cy, col, it.on)
		}
	}
}

// flag draws the small country flag at the left of a language button.
func (p *painter) flag(it item) {
	img := flagImgs[it.flag]
	if img == 0 {
		return
	}
	fw, fh := px(20), px(15)
	call(pGdipInterp, p.g, 7)
	call(pGdipDrawImg, p.g, img, iu(int(it.r.l)+px(10)), iu(int(it.r.t+it.r.b)/2-fh/2), uintptr(fw), uintptr(fh))
}

// ---------------------------------------------------------------- flags, new icons, safety net

//go:embed flags.raw
var flagsRaw []byte

var (
	flagCodes  = []string{"gb", "us", "de", "tr", "az", "es", "fr", "pl", "ru", "pt", "it", "sa", "id", "bd", "cn", "in", "pk", "jp", "vn", "ng", "tz", "ph", "ir", "kr", "th", "mm", "uz", "kz", "tm", "kg", "ua", "md", "nl", "ro", "hu", "se", "cz", "es-ct", "af", "et", "gr", "iq", "kh", "lk", "mg", "my", "np", "so", "za", "tj", "am", "ge", "il", "bg", "rs", "dk"}
	flagImgs   = map[string]uintptr{}
	escapeSink unsafe.Pointer
	keepStr    = map[string]*uint16{}
)

// loadFlags turns the embedded 40x30 flag pictures into GDI+ bitmaps (once, at start-up).
func loadFlags() {
	const size = 40 * 30 * 4
	for i, c := range flagCodes {
		if (i+1)*size > len(flagsRaw) {
			break
		}
		var img uintptr
		call(pGdipBitmap, 40, 30, 40*4, 0x26200A, uintptr(unsafe.Pointer(&flagsRaw[i*size])), ptr(&img))
		flagImgs[c] = img
	}
}

// strPtr returns a Windows string pointer that stays alive for the whole run (start-up only).
func strPtr(s string) uintptr {
	p, ok := keepStr[s]
	if !ok {
		p = u16(s)
		keepStr[s] = p
	}
	return uintptr(unsafe.Pointer(p))
}

// guard is deferred in every callback and goroutine: instead of letting an unexpected error close Lumistar,
// it writes the details to crash.log in the Lumistar data folder and keeps the program running.
func guard() {
	if r := recover(); r != nil {
		logPanic(r)
	}
}

func logPanic(r any) {
	diagLog("ERROR", "crash", "panic: %v", r)
	appendLog("crash.log", fmt.Sprintf("%s  Lumistar %s  panic: %v\n%s\nLast events:\n%s\n\n",
		time.Now().Format(time.RFC3339), releaseText, r, debug.Stack(), strings.Join(recentEvents(), "\n")))
}

// ---------------------------------------------------------------- hollow outlined icons, hotkeys, help scrolling

var (
	workH      int // tallest panel that fits the screen
	helpScroll int // how far the help page is scrolled
)

// outline draws a hollow symbol centered on (cx, cy). slash adds the muted line (top right to bottom left).
func (p *painter) outline(icon, cx, cy int, col uint32, slash bool) {
	s := float64(scale) / 100
	pen := p.pen(col, 1.0*s)
	switch icon {
	case 6: // speaker with sound waves, centered
		ox := cx - px(1)
		pts := make([]point, 6)
		for i, d := range [][2]int{{-7, -3}, {-4, -3}, {0, -7}, {0, 7}, {-4, 3}, {-7, 3}} {
			pts[i] = point{int32(ox + px(d[0])), int32(cy + px(d[1]))}
		}
		p.outlinePoly(pen, pts)
		p.arc(pen, ox-px(5), cy-px(5), px(10), px(10), -50, 100)
		p.arc(pen, ox-px(9), cy-px(9), px(18), px(18), -50, 100)
	case 7: // gear: toothed outline with a hollow center, like the Windows settings gear
		const teeth = 8
		ro, ri := 8*s, 6.3*s
		pts := make([]point, 0, teeth*4)
		for k := range teeth {
			base := float64(k) * 2 * math.Pi / teeth
			for _, c := range []struct{ a, r float64 }{{-0.32, ri}, {-0.17, ro}, {0.17, ro}, {0.32, ri}} {
				ang := base + c.a
				pts = append(pts, point{int32(cx + int(math.Round(math.Cos(ang)*c.r))), int32(cy + int(math.Round(math.Sin(ang)*c.r)))})
			}
		}
		p.outlinePoly(pen, pts)
		hr := int(math.Round(2.6 * s))
		p.arc(pen, cx-hr, cy-hr, 2*hr, 2*hr, 0, 360)
	case 11: // screenshot: four corner brackets
		x0, x1, y0, y1, l := cx-px(7), cx+px(7), cy-px(6), cy+px(6), px(4)
		p.line(pen, x0, y0, x0+l, y0)
		p.line(pen, x0, y0, x0, y0+l)
		p.line(pen, x1, y0, x1-l, y0)
		p.line(pen, x1, y0, x1, y0+l)
		p.line(pen, x0, y1, x0+l, y1)
		p.line(pen, x0, y1, x0, y1-l)
		p.line(pen, x1, y1, x1-l, y1)
		p.line(pen, x1, y1, x1, y1-l)
	}
	if slash && icon == 6 {
		p.line(pen, cx+px(8), cy-px(8), cx-px(8), cy+px(8))
	}
}

// ---------------------------------------------------------------- themes

var themeKeys = []string{"default", "light", "bfw", "wfb", "bl"}

// themeNames are proper names and stay in English in every language.
var themeNames = []string{"Default", "Light", "Black Fading to White", "White Fading to Black", "Black Light"}

func themeFromText(text string) int {
	return max(slices.Index(themeKeys, settingValue(text, "theme")), 0) // 0 is the Default theme
}

// setTheme switches the palette, the tray icon and the logo color, and keeps the themes list open.
func setTheme(t int) {
	mu.Lock()
	settingsMu.Lock()
	theme = t
	settingsMu.Unlock()
	mu.Unlock()
	saveSettings()
	setTrayIcon(t)
	relayout()
}

// setTrayIcon swaps the tray icon in place. Default and Light keep the original icon (resource 1).
func setTrayIcon(t int) {
	id := uintptr(1)
	switch t {
	case 2:
		id = 2
	case 3:
		id = 3
	case 4:
		id = 4
	}
	inst := call(pModule, 0)
	small := call(pLoadImage, inst, id, 1, call(pMetrics, 49), call(pMetrics, 50), 0x8000) // LR_SHARED: no new handle per switch
	if small == 0 {
		return
	}
	nid.icon = small
	call(pNotify, 1, ptr(&nid)) // NIM_MODIFY
}

// blendRGB mixes two 0xRRGGBB colors.
func blendRGB(a, b uint32, t float64) uint32 {
	ch := func(sh uint) uint32 {
		x, y := float64((a>>sh)&0xff), float64((b>>sh)&0xff)
		return uint32(math.Round(x + (y-x)*t))
	}
	return ch(16)<<16 | ch(8)<<8 | ch(0)
}

// gradientAt is the background color of a fading theme at the middle of r, in a panel h pixels high.
func gradientAt(pal palette, r rect, h int) uint32 {
	return blendRGB(pal.bg, pal.bgEnd, float64(r.t+r.b)/2/float64(max(h-1, 1)))
}

// onSurface reports whether the middle of r is on a card or a button, which have their own solid color.
func onSurface(items []item, r rect) bool {
	x, y := (r.l+r.r)/2, (r.t+r.b)/2
	return slices.ContainsFunc(items, func(it item) bool {
		return (it.kind == kCard || it.kind == kButton) && x >= it.r.l && x < it.r.r && y >= it.r.t && y < it.r.b
	})
}

// contrast is the WCAG contrast ratio of two 0xRRGGBB colors, from 1 (none) to 21.
func contrast(a, b uint32) float64 {
	lum := func(c uint32) float64 {
		ch := func(sh uint) float64 {
			v := float64((c>>sh)&0xff) / 255
			if v <= 0.04045 {
				return v / 12.92
			}
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return 0.2126*ch(16) + 0.7152*ch(8) + 0.0722*ch(0)
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// readable returns fg when it can be read on bg, and otherwise near-black or near-white.
func readable(fg, bg uint32) uint32 {
	const dark, pale = uint32(0x111111), uint32(0xf5f5f5)
	if contrast(fg, bg) >= 4.5 {
		return fg
	}
	if contrast(dark, bg) > contrast(pale, bg) {
		return dark
	}
	return pale
}

// fillBackground paints the panel background. Fading themes blend from bg to bgEnd in 3-pixel bands.
func fillBackground(dc uintptr, pal palette, w, h int) {
	if !pal.fade {
		bg := call(pSolidBrush, bgr(pal.bg))
		full := rc(0, 0, w, h)
		call(pFillRect, dc, ptr(&full), bg)
		call(pDeleteObj, bg)
		return
	}
	const band = 3
	for y := 0; y < h; y += band {
		t := float64(y) / float64(max(h-1, 1))
		b := call(pSolidBrush, bgr(blendRGB(pal.bg, pal.bgEnd, t)))
		r := rc(0, y, w, min(y+band, h))
		call(pFillRect, dc, ptr(&r), b)
		call(pDeleteObj, b)
	}
}

// buildThemes is the themes list: the five themes in two columns, with Back and the title on top.
func buildThemes(s snapshot) ([]item, int) {
	it := make([]item, 0, 2+len(themeNames))
	W, pad := panelW(false), px(16)
	y, bh := px(14), px(28)
	bw := max(px(64), textW(0, tx("back"))+px(24))
	it = append(it, item{kind: kButton, id: "backthemes", r: rc(pad, y, pad+bw, y+bh), text: tx("back"), flags: tCenter})
	it = append(it, item{kind: kText, r: rc(pad+bw+px(12), y, W-pad, y+bh), text: tx("themes"), font: 1, flags: tLeft})
	y += bh + px(14)
	gap, rowH := px(8), px(36)
	colW := (W - 2*pad - gap) / 2
	for i := range themeNames {
		x := pad + (i%2)*(colW+gap)
		yy := y + (i/2)*(rowH+gap)
		it = append(it, item{kind: kButton, id: "T" + strconv.Itoa(i), on: i == s.theme, text: themeNames[i], flags: tCenter, r: rc(x, yy, x+colW, yy+rowH)})
	}
	rows := (len(themeNames) + 1) / 2
	return it, y + rows*(rowH+gap) + px(8)
}

// The five themes, in the order of themeKeys. Fading themes run from bg (top) to bgEnd (bottom).
var themePalettes = []palette{
	dark,
	bright,
	// Black Fading to White: purple becomes white, white becomes black
	{0x000000, 0x1a1a1a, 0xffffff, 0xaaaaaa, 0xffffff, 0xffffff, 0x444444, 0x272727, 0xffffff, 0x000000, true},
	// White Fading to Black: the exact inverse of the theme above
	{0xffffff, 0xe5e5e5, 0x000000, 0x555555, 0x000000, 0x000000, 0xbbbbbb, 0xd8d8d8, 0x000000, 0xffffff, true},
	{0xffffff, 0xf5f2fc, 0x1c1530, 0x6a5f87, 0x000000, 0x000000, 0xddd5f2, 0xe6e0f5, 0, 0xffffff, false}, // Black Light
}

// ---------------------------------------------------------------- release line, data folder

const releaseText = "v1.7.3"

// releaseColor is a fixed, bright purple. It does not change with the theme.
const releaseColor = uint32(0xC084FC)

var subFonts = map[int]uintptr{}

// subFont returns a Segoe UI semibold font of the given point size, created once per size.
func subFont(pt int) uintptr {
	if f, ok := subFonts[pt]; ok {
		return f
	}
	f := call(pCreateFont, iu(-px(pt)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u16("Segoe UI"))))
	subFonts[pt] = f
	return f
}

// pickSubFont picks the largest size (13 down to 6) whose release line fits in maxW.
func pickSubFont(maxW int) uintptr {
	for pt := 13; pt >= 6; pt-- {
		if textWHandle(subFont(pt), releaseText) <= maxW {
			return subFont(pt)
		}
	}
	return subFont(6)
}

// itemFont is the font a text item is drawn with.
func itemFont(it item) uintptr {
	if it.fontH != 0 {
		return it.fontH
	}
	return fonts[it.font]
}

// dataDir is where every Lumistar file lives: %USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar.
// dataDir returns "" when the user profile is unknown. Writers then do nothing, so no file is ever
// created outside the data folder (a relative path would land in the working directory).
func dataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "AppData", "LocalLow", "fuwifur", "Lumistar")
}

// dataFile returns the full path of a file in the data folder, or "" when there is no data folder.
func dataFile(name string) string {
	dir := dataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func settingsPath() string {
	return dataFile("settings.txt")
}

// sysDLL loads a Windows DLL by its full path in %SystemRoot%\System32, so a DLL placed next to the program is never loaded.
// showRunningPanel asks the copy of Lumistar that is already running to open its panel.
func showRunningPanel() {
	other := call(pFindWindow, uintptr(unsafe.Pointer(sClass)), 0)
	if other == 0 {
		return
	}
	call(pAllowSetFG, ^uintptr(0)) // any process: the running copy may take the focus
	call(pPostMessage, other, wmShow, 0, 0)
}

func sysDLL(name string) *syscall.LazyDLL {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return syscall.NewLazyDLL(filepath.Join(root, "System32", name))
}
