package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var user = syscall.NewLazyDLL("user32.dll")
var kernel = syscall.NewLazyDLL("kernel32.dll")
var gdi = syscall.NewLazyDLL("gdi32.dll")
var dwm = syscall.NewLazyDLL("dwmapi.dll")
var u = user.NewProc
var g = gdi.NewProc
var k = kernel.NewProc
var inst, icon, brush, editBrush, font, titleFont uintptr
var window, hostEdit, portEdit, passEdit, sourceEdit, statusLabel, connectButton, saveButton uintptr
var showButton uintptr
var visiblePassword, busy bool
var captured image.Image
var current settings
var password string
var overlay bool
var pixels []byte
var frameDC, frameBitmap, previousBitmap uintptr
var framePainted, previewOnly bool
var paintError string
var imageWidth, imageHeight int
var primaryWidth, primaryHeight int
var seenLightshot bool
var otherTicks, launchTicks int
var resultChan = make(chan setupResult, 1)

type setupResult struct {
	names  []string
	err    error
	s      settings
	pw     string
	saving bool
}
type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }
type msg struct {
	Hwnd           uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Pt             point
	Private        uint32
}
type wndClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background uintptr
	MenuName, ClassName                *uint16
	SmallIcon                          uintptr
}
type paint struct {
	HDC                uintptr
	Erase              int32
	Rect               rect
	Restore, IncUpdate int32
	Reserved           [32]byte
}
type bitmapHeader struct {
	Size                   uint32
	Width, Height          int32
	Planes, BitCount       uint16
	Compression, SizeImage uint32
	XPels, YPels           int32
	ClrUsed, ClrImportant  uint32
}
type bitmapInfo struct {
	Header bitmapHeader
	Colors [1]uint32
}

var stringRing [128]*uint16
var stringIndex int

func p(s string) uintptr {
	v, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	stringRing[stringIndex] = v
	stringIndex = (stringIndex + 1) % len(stringRing)
	return uintptr(unsafe.Pointer(v))
}
func rgbColor(r, g, b uint32) uintptr { return uintptr(r | g<<8 | b<<16) }
func send(h, m, a, b uintptr) uintptr { r, _, _ := u("SendMessageW").Call(h, m, a, b); return r }
func set(h uintptr, s string)         { send(h, 0xc, 0, p(s)) }
func text(h uintptr) string {
	n := send(h, 0xe, 0, 0)
	if n > 32768 {
		n = 32768
	}
	b := make([]uint16, n+1)
	send(h, 0xd, n+1, uintptr(unsafe.Pointer(&b[0])))
	return syscall.UTF16ToString(b)
}
func message(s string)     { u("MessageBoxW").Call(0, p(s), p("FrameSnap"), 0x10|0x10000) }
func metric(n uintptr) int { r, _, _ := u("GetSystemMetrics").Call(n); return int(r) }
func neg(i int) uintptr    { return uintptr(i) }
func create(ex uintptr, cls, label string, style uintptr, x, y, w, h int, parent, id uintptr) uintptr {
	a, _, _ := u("CreateWindowExW").Call(ex, p(cls), p(label), style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, id, inst, 0)
	return a
}
func ctl(cls, label string, style uintptr, x, y, w, h int, id uintptr) uintptr {
	a := create(0, cls, label, 0x50000000|style, x, y, w, h, window, id)
	send(a, 0x30, font, 1)
	return a
}
func label(s string, x, y, w, h int) uintptr { return ctl("STATIC", s, 0, x, y, w, h, 0) }
func button(s string, x, y, w, h int, id uintptr) uintptr {
	return ctl("BUTTON", s, 0x10000|0xb, x, y, w, h, id)
}
func darkTitle(h uintptr) {
	v := int32(1)
	dwm.NewProc("DwmSetWindowAttribute").Call(h, 20, uintptr(unsafe.Pointer(&v)), 4)
}
func centerCursor() {
	var pt point
	u("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	if pt.X < 0 || pt.Y < 0 || int(pt.X) >= primaryWidth || int(pt.Y) >= primaryHeight {
		u("SetCursorPos").Call(uintptr(primaryWidth/2), uintptr(primaryHeight/2))
	}
}
func initNative() {
	if pr := u("SetProcessDpiAwarenessContext"); pr.Find() == nil {
		r, _, _ := pr.Call(^uintptr(3))
		if r == 0 {
			u("SetProcessDPIAware").Call()
		}
	} else {
		u("SetProcessDPIAware").Call()
	}
	inst, _, _ = k("GetModuleHandleW").Call(0)
	icon, _, _ = u("LoadImageW").Call(inst, 101, 1, 32, 32, 0)
	brush, _, _ = g("CreateSolidBrush").Call(rgbColor(24, 24, 24))
	editBrush, _, _ = g("CreateSolidBrush").Call(rgbColor(42, 42, 42))
	dpi := 96
	if pr := u("GetDpiForSystem"); pr.Find() == nil {
		d, _, _ := pr.Call()
		if d > 0 {
			dpi = int(d)
		}
	}
	scale = float64(dpi) / 96
	font, _, _ = g("CreateFontW").Call(neg(int(15*scale)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, p("Segoe UI"))
	titleFont, _, _ = g("CreateFontW").Call(neg(int(26*scale)), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5, 0, p("Segoe UI"))
	cursor, _, _ := u("LoadCursorW").Call(0, 32512)
	class := wndClass{Size: uint32(unsafe.Sizeof(wndClass{})), Proc: syscall.NewCallback(proc), Instance: inst, Icon: icon, SmallIcon: icon, Cursor: cursor, Background: brush, ClassName: syscall.StringToUTF16Ptr("FrameSnapWindow")}
	u("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
}

var scale = 1.0

func s(v int) int                        { return int(float64(v)*scale + 0.5) }
func L(t string, x, y, w, h int) uintptr { return label(t, s(x), s(y), s(w), s(h)) }
func E(t string, style uintptr, x, y, w, h int, id uintptr) uintptr {
	a := create(0x200, "EDIT", t, 0x50010080|style, s(x), s(y), s(w), s(h), window, id)
	send(a, 0x30, font, 1)
	send(a, 0xd3, 3, uintptr(s(6))|uintptr(s(6))<<16)
	return a
}
func B(t string, x, y, w, h int, id uintptr) uintptr { return button(t, s(x), s(y), s(w), s(h), id) }
func setup() {
	overlay = false
	w, h := s(506), s(414)
	window = create(0x10000, "FrameSnapWindow", "FrameSnap Settings (1.0.0)", 0x00ca0000, (metric(0)-w)/2, (metric(1)-h)/2, w, h, 0, 0)
	if window == 0 {
		message("Unable to create settings window.")
		return
	}
	darkTitle(window)
	title := L("FrameSnap", 22, 18, 440, 33)
	send(title, 0x30, titleFont, 1)
	L("Capture OBS sources with Lightshot.", 22, 55, 450, 22)
	L("OBS host", 22, 90, 330, 18)
	L("Port", 364, 90, 100, 18)
	hostEdit = E(current.Host, 0, 22, 112, 326, 29, 101)
	portEdit = E(strconv.Itoa(current.Port), 0x2000, 364, 112, 100, 29, 102)
	L("WebSocket password", 22, 154, 440, 18)
	passEdit = E(password, 0x20, 22, 176, 350, 29, 103)
	showButton = B("Show", 384, 176, 80, 29, 104)
	L("OBS source", 22, 220, 440, 18)
	sourceEdit = ctl("COMBOBOX", current.Source, 0x00200000|0x10000|2|0x200, s(22), s(242), s(442), s(180), 105)
	set(sourceEdit, current.Source)
	statusLabel = L("Connect to list available sources.", 22, 282, 442, 42)
	connectButton = B("Connect", 22, 330, 108, 32, 106)
	saveButton = B("Save", 304, 330, 160, 32, 107)
	u("ShowWindow").Call(window, 5)
	u("UpdateWindow").Call(window)
	loop()
}
func readSetup(saving bool) {
	if busy {
		return
	}
	port, e := strconv.Atoi(strings.TrimSpace(text(portEdit)))
	if e != nil || port < 1 || port > 65535 {
		set(statusLabel, "Enter a port between 1 and 65535.")
		return
	}
	cfg := settings{Host: strings.TrimSpace(text(hostEdit)), Port: port, Source: strings.TrimSpace(text(sourceEdit))}
	pw := text(passEdit)
	if cfg.Host == "" {
		set(statusLabel, "Enter an OBS host.")
		return
	}
	if saving && cfg.Source == "" {
		set(statusLabel, "Select or enter a source first.")
		return
	}
	busy = true
	if saving {
		set(statusLabel, "Saving settings...")
	} else {
		set(statusLabel, "Connecting to OBS...")
	}
	u("EnableWindow").Call(connectButton, 0)
	u("EnableWindow").Call(saveButton, 0)
	hw := window
	go func() {
		r := setupResult{s: cfg, pw: pw, saving: saving}
		if saving {
			r.err = save(cfg, pw)
		} else {
			r.names, r.err = sources(cfg, pw)
		}
		resultChan <- r
		u("PostMessageW").Call(hw, 0x8001, 0, 0)
	}()
}
func finishSetup() {
	r := <-resultChan
	busy = false
	u("EnableWindow").Call(connectButton, 1)
	u("EnableWindow").Call(saveButton, 1)
	if r.err != nil {
		set(statusLabel, r.err.Error())
		return
	}
	if r.saving {
		current = r.s
		password = r.pw
		set(statusLabel, "Settings saved.")
		return
	}
	send(sourceEdit, 0x14b, 0, 0)
	for _, n := range r.names {
		send(sourceEdit, 0x143, 0, p(n))
	}
	set(sourceEdit, chooseSource(r.names, r.s.Source))
	if len(r.names) == 0 {
		set(statusLabel, "Connected. No capture sources found.")
	} else {
		set(statusLabel, fmt.Sprintf("Connected. %d capture sources found.", len(r.names)))
	}
}

type drawItem struct {
	Type, ID, ItemID, Action, State uint32
	Hwnd, HDC                       uintptr
	R                               rect
	Data                            uintptr
}

func drawButton(l uintptr) uintptr {
	d := (*drawItem)(unsafe.Pointer(l))
	bg := rgbColor(48, 48, 48)
	fg := rgbColor(242, 242, 242)
	if d.ID == 107 {
		bg = rgbColor(224, 224, 224)
		fg = rgbColor(22, 22, 22)
	}
	if d.State&1 != 0 {
		bg = rgbColor(95, 95, 95)
		fg = rgbColor(255, 255, 255)
	}
	if d.State&4 != 0 {
		bg = rgbColor(37, 37, 37)
		fg = rgbColor(125, 125, 125)
	}
	br, _, _ := g("CreateSolidBrush").Call(bg)
	u("FillRect").Call(d.HDC, uintptr(unsafe.Pointer(&d.R)), br)
	g("DeleteObject").Call(br)
	g("SetBkMode").Call(d.HDC, 1)
	g("SetTextColor").Call(d.HDC, fg)
	g("SelectObject").Call(d.HDC, font)
	t := text(d.Hwnd)
	u("DrawTextW").Call(d.HDC, p(t), neg(-1), uintptr(unsafe.Pointer(&d.R)), 0x25)
	if d.State&0x10 != 0 {
		r := d.R
		r.Left += 3
		r.Top += 3
		r.Right -= 3
		r.Bottom -= 3
		u("DrawFocusRect").Call(d.HDC, uintptr(unsafe.Pointer(&r)))
	}
	return 1
}
func foreground() uintptr { h, _, _ := u("GetForegroundWindow").Call(); return h }
func lightshotForeground() bool {
	h := foreground()
	if h == 0 {
		return false
	}
	var pid uint32
	u("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	ph, _, _ := k("OpenProcess").Call(0x1000, 0, uintptr(pid))
	if ph == 0 {
		return false
	}
	defer k("CloseHandle").Call(ph)
	var b [2048]uint16
	n := uint32(len(b))
	r, _, _ := k("QueryFullProcessImageNameW").Call(ph, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)))
	if r == 0 {
		return false
	}
	name := strings.ToLower(filepath.Base(syscall.UTF16ToString(b[:n])))
	return strings.Contains(name, "lightshot") || strings.Contains(name, "prntscr")
}
func printScreen() { u("keybd_event").Call(0x2c, 0, 0, 0); u("keybd_event").Call(0x2c, 0, 2, 0) }
func launch() {
	if !framePainted || paintError != "" {
		return
	}
	centerCursor()
	u("SetForegroundWindow").Call(window)
	if foreground() != window {
		return
	}
	u("SetWindowPos").Call(window, neg(-2), 0, 0, 0, 0, 0x13)
	u("RedrawWindow").Call(window, 0, 0, 0x101)
	g("GdiFlush").Call()
	if pr := dwm.NewProc("DwmFlush"); pr.Find() == nil {
		pr.Call()
	}
	if !framePainted || paintError != "" {
		return
	}
	printScreen()
	u("KillTimer").Call(window, 1)
	u("SetTimer").Call(window, 2, 250, 0)
}
func watch() {
	if lightshotForeground() {
		seenLightshot = true
		otherTicks = 0
	} else if seenLightshot {
		otherTicks++
		if otherTicks >= 3 {
			u("DestroyWindow").Call(window)
		}
	}
}
func releaseFrame() {
	if frameDC != 0 && previousBitmap != 0 {
		g("SelectObject").Call(frameDC, previousBitmap)
	}
	if frameBitmap != 0 {
		g("DeleteObject").Call(frameBitmap)
	}
	if frameDC != 0 {
		g("DeleteDC").Call(frameDC)
	}
	frameDC, frameBitmap, previousBitmap = 0, 0, 0
	pixels = nil
}
func prepareFrame(img image.Image) error {
	pixels, imageWidth, imageHeight = framePixels(img)
	if len(pixels) == 0 {
		return fmt.Errorf("Empty captured frame.")
	}
	frameDC, _, _ = g("CreateCompatibleDC").Call(0)
	if frameDC == 0 {
		return fmt.Errorf("Cannot create preview device context.")
	}
	bi := bitmapInfo{Header: bitmapHeader{Size: 40, Width: int32(imageWidth), Height: -int32(imageHeight), Planes: 1, BitCount: 32, SizeImage: uint32(len(pixels))}}
	var bits uintptr
	frameBitmap, _, _ = g("CreateDIBSection").Call(frameDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if frameBitmap == 0 || bits == 0 {
		return fmt.Errorf("Cannot create preview bitmap.")
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(bits)), len(pixels)), pixels)
	previousBitmap, _, _ = g("SelectObject").Call(frameDC, frameBitmap)
	if previousBitmap == 0 || previousBitmap == ^uintptr(0) {
		previousBitmap = 0
		return fmt.Errorf("Cannot select preview bitmap.")
	}
	pixels = nil
	return nil
}
func drawImage(h uintptr) {
	var ps paint
	dc, _, _ := u("BeginPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	defer u("EndPaint").Call(h, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	var r rect
	u("GetClientRect").Call(h, uintptr(unsafe.Pointer(&r)))
	black, _, _ := g("GetStockObject").Call(4)
	u("FillRect").Call(dc, uintptr(unsafe.Pointer(&r)), black)
	if frameDC == 0 {
		return
	}
	w, hg := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w <= 0 || hg <= 0 {
		return
	}
	dw, dh := fitFrame(w, hg, imageWidth, imageHeight)
	x, y := uintptr((w-dw)/2), uintptr((hg-dh)/2)
	var ok uintptr
	if dw == imageWidth && dh == imageHeight {
		ok, _, _ = g("BitBlt").Call(dc, x, y, uintptr(dw), uintptr(dh), frameDC, 0, 0, 0xcc0020)
	} else {
		previousMode, _, _ := g("SetStretchBltMode").Call(dc, 4)
		if previousMode != 0 {
			g("SetBrushOrgEx").Call(dc, 0, 0, 0)
			ok, _, _ = g("StretchBlt").Call(dc, x, y, uintptr(dw), uintptr(dh), frameDC, 0, 0, uintptr(imageWidth), uintptr(imageHeight), 0xcc0020)
			g("SetStretchBltMode").Call(dc, previousMode)
		}
	}
	framePainted = ok != 0
	if !framePainted {
		paintError = "Windows could not draw the OBS frame. Run FrameSnap.exe diagnose to check the original image."
	}
}
func captureOverlay(img image.Image) {
	overlay = true
	defer releaseFrame()
	if err := prepareFrame(img); err != nil {
		message(err.Error())
		return
	}
	primaryWidth, primaryHeight = metric(0), metric(1)
	window = create(0x80|8, "FrameSnapWindow", "FrameSnap", 0x80000000, 0, 0, primaryWidth, primaryHeight, 0, 0)
	if window == 0 {
		message("Unable to display captured frame.")
		return
	}
	u("ShowWindow").Call(window, 5)
	u("SetForegroundWindow").Call(window)
	u("RedrawWindow").Call(window, 0, 0, 0x101)
	if paintError != "" {
		u("DestroyWindow").Call(window)
		message(paintError)
		return
	}
	if !previewOnly {
		u("SetTimer").Call(window, 1, 500, 0)
	}
	loop()
}
func diagnose(img image.Image) error {
	f, err := os.CreateTemp("", "FrameSnap-*.png")
	if err != nil {
		return err
	}
	name := f.Name()
	err = png.Encode(f, img)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(name)
		return err
	}
	r, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, p("open"), p(name), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("Original OBS image saved to %s", name)
	}
	return nil
}
func proc(h uintptr, m uint32, w, l uintptr) uintptr {
	switch m {
	case 2:
		if overlay {
			u("KillTimer").Call(h, 1)
			u("KillTimer").Call(h, 2)
		}
		u("PostQuitMessage").Call(0)
		return 0
	case 0x10:
		if !busy {
			u("DestroyWindow").Call(h)
		}
		return 0
	case 0x8001:
		if !overlay {
			finishSetup()
			return 0
		}
	case 0x111:
		if !overlay {
			switch w & 0xffff {
			case 104:
				visiblePassword = !visiblePassword
				ch := uintptr(0x25cf)
				if visiblePassword {
					ch = 0
					set(showButton, "Hide")
				} else {
					set(showButton, "Show")
				}
				send(passEdit, 0xcc, ch, 0)
				u("InvalidateRect").Call(passEdit, 0, 1)
			case 106:
				readSetup(false)
			case 107:
				readSetup(true)
			}
			return 0
		}
	case 0x2b:
		if !overlay {
			return drawButton(l)
		}
	case 0x133, 0x138, 0x134:
		if !overlay {
			g("SetTextColor").Call(w, rgbColor(236, 236, 236))
			if m == 0x133 || m == 0x134 {
				g("SetBkColor").Call(w, rgbColor(42, 42, 42))
				return editBrush
			}
			g("SetBkColor").Call(w, rgbColor(24, 24, 24))
			return brush
		}
	case 0xf:
		if overlay {
			drawImage(h)
			return 0
		}
	case 0x100:
		if overlay {
			if w == 27 {
				u("DestroyWindow").Call(h)
				return 0
			}
			if w == 120 {
				previewOnly = false
				launch()
				return 0
			}
		}
	case 0x113:
		if overlay {
			if w == 1 {
				launchTicks++
				if paintError != "" {
					u("KillTimer").Call(h, 1)
					u("DestroyWindow").Call(h)
					message(paintError)
				} else if launchTicks <= 5 {
					launch()
				} else {
					u("KillTimer").Call(h, 1)
				}
			} else if w == 2 {
				watch()
			}
			return 0
		}
	}
	r, _, _ := u("DefWindowProcW").Call(h, uintptr(m), w, l)
	return r
}
func loop() {
	var m msg
	for {
		r, _, _ := u("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if !overlay {
			if v, _, _ := u("IsDialogMessageW").Call(window, uintptr(unsafe.Pointer(&m))); v != 0 {
				continue
			}
		}
		u("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		u("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}
func main() {
	runtime.LockOSThread()
	mutex, _, e := k("CreateMutexW").Call(0, 1, p("Local\\FrameSnapV1"))
	if mutex == 0 {
		return
	}
	defer k("CloseHandle").Call(mutex)
	if e == syscall.Errno(183) {
		return
	}
	defer k("ReleaseMutex").Call(mutex)
	initNative()
	current, password, e = load()
	if e != nil {
		message("Cannot load settings. Open settings to reconfigure.\n" + e.Error())
		current = settings{Host: "127.0.0.1", Port: 4455}
		password = ""
	}
	previewOnly = len(os.Args) > 1 && strings.EqualFold(os.Args[1], "preview")
	diagnostic := len(os.Args) > 1 && strings.EqualFold(os.Args[1], "diagnose")
	force := len(os.Args) > 1 && (strings.EqualFold(os.Args[1], "settings") || strings.EqualFold(os.Args[1], "/setup"))
	if force || current.Source == "" {
		setup()
		return
	} else {
		captured, e = screenshot(current, password)
		if e != nil {
			message(e.Error() + "\n\nCheck OBS WebSocket settings. Run FrameSnap.exe settings to reconfigure.")
			return
		}
		if _, err := os.Stat(pathConfig()); os.IsNotExist(err) {
			if err = save(current, password); err != nil {
				message("Could not migrate settings: " + err.Error())
			}
		}
	}
	if diagnostic {
		if err := diagnose(captured); err != nil {
			message(err.Error())
		}
		return
	}
	captureOverlay(captured)
}
