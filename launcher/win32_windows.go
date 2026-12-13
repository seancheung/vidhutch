package main

import (
	"math"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The launcher uses Win32 controls so setup works offline with just the .exe.
var (
	user          = windows.NewLazySystemDLL("user32.dll")
	gdi           = windows.NewLazySystemDLL("gdi32.dll")
	dwm           = windows.NewLazySystemDLL("dwmapi.dll")
	createWindow  = user.NewProc("CreateWindowExW")
	destroyWindow = user.NewProc("DestroyWindow")
	showWindow    = user.NewProc("ShowWindow")
	invalidate    = user.NewProc("InvalidateRect")
	send          = user.NewProc("SendMessageW")
	post          = user.NewProc("PostMessageW")
	setFocus      = user.NewProc("SetFocus")
	getFocus      = user.NewProc("GetFocus")
	getText       = user.NewProc("GetWindowTextW")
	setText       = user.NewProc("SetWindowTextW")
	getDC         = user.NewProc("GetDC")
	releaseDC     = user.NewProc("ReleaseDC")
	drawText      = user.NewProc("DrawTextW")
	fillRect      = user.NewProc("FillRect")
	createBrush   = gdi.NewProc("CreateSolidBrush")
	selectObj     = gdi.NewProc("SelectObject")
	deleteObj     = gdi.NewProc("DeleteObject")
	textColor     = gdi.NewProc("SetTextColor")
	bgColor       = gdi.NewProc("SetBkColor")
	active        *window
)

type rect struct{ Left, Top, Right, Bottom int32 }
type point struct{ X, Y int32 }
type message struct {
	Hwnd    uintptr
	ID      uint32
	W, L    uintptr
	Time    uint32
	Pt      point
	Private uint32
}
type windowClass struct {
	Size, Style                   uint32
	Callback                      uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
	SmallIcon                     uintptr
}
type paintInfo struct {
	DC              uintptr
	Erase           int32
	Area            rect
	Restore, Update int32
	Reserved        [32]byte
}
type control struct {
	handle                uintptr
	label                 string
	box                   rect
	ink                   uintptr
	button, primary, edit bool
	level                 int
}

type surface struct {
	hwnd, instance, brush, fieldBrush uintptr
	normal, bold, heading             uintptr
	scale                             float64
	controls                          map[uintptr]*control
	labels                            uintptr
	animate                           bool
	running                           bool
}

const (
	winWidth         = 652
	winHeight        = 566
	background       = 0x191614
	foreground       = 0xf5f3ef
	muted            = 0xb3aaa5
	accent           = 0x54b4ff
	field            = 0x26221f
	line             = 0x433d38
	danger           = 0x999aff
	wmCommand        = 0x111
	wmRoots          = 0x8001
	wmSetFont        = 0x30
	wmPaint          = 0xf
	wmDrawItem       = 0x2b
	wmTimer          = 0x113
	wmCtlColorEdit   = 0x133
	wmCtlColorButton = 0x135
	wmCtlColorStatic = 0x138
	wmKeyDown        = 0x100
	wmDestroy        = 2
)

func wide(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

func (s *surface) px(n int) int32 { return int32(math.Round(float64(n) * s.scale)) }
func (s *surface) box(x, y, w, h int) rect {
	return rect{s.px(x), s.px(y), s.px(x + w), s.px(y + h)}
}

func (s *surface) font(size, weight int) uintptr {
	font, _, _ := gdi.NewProc("CreateFontW").Call(uintptr(-s.px(size)), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
	return font
}

func (w *window) create() {
	active = w
	user.NewProc("SetProcessDPIAware").Call()
	var area rect
	spi := user.NewProc("SystemParametersInfoW")
	spi.Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0)
	var animate int32
	spi.Call(0x1042, 0, uintptr(unsafe.Pointer(&animate)), 0)
	w.animate = animate != 0
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	w.scale = math.Min(float64(dpi)/96, math.Min(float64(area.Right-area.Left)/(winWidth+24), float64(area.Bottom-area.Top)/(winHeight+58)))
	if w.scale <= 0 {
		w.scale = 1
	}
	w.normal, w.bold, w.heading = w.font(15, 400), w.font(15, 600), w.font(22, 650)
	w.brush, _, _ = createBrush.Call(background)
	w.fieldBrush, _, _ = createBrush.Call(field)
	w.instance, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	class := windowClass{Callback: windows.NewCallback(dispatch), Name: wide("VidHutchLauncher"), Cursor: cursor, Brush: w.brush, Instance: w.instance}
	class.Size = uint32(unsafe.Sizeof(class))
	atom, _, err := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		panic(err)
	}
	const style = 0x02ca0000 // clip children, caption, system menu, minimize
	size := w.box(0, 0, winWidth, winHeight)
	user.NewProc("AdjustWindowRect").Call(uintptr(unsafe.Pointer(&size)), style, 0)
	width, height := size.Right-size.Left, size.Bottom-size.Top
	x, y := (area.Left+area.Right-width)/2, (area.Top+area.Bottom-height)/2
	w.hwnd, _, err = createWindow.Call(0, atom, uintptr(unsafe.Pointer(wide(w.text("title")))), style, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, w.instance, 0)
	if w.hwnd == 0 {
		panic(err)
	}
	dark := uint32(1)
	for _, key := range []uintptr{19, 20} {
		dwm.NewProc("DwmSetWindowAttribute").Call(w.hwnd, key, uintptr(unsafe.Pointer(&dark)), 4)
	}
	w.render()
}

func (w *window) dispose() {
	user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(wide("VidHutchLauncher"))), w.instance)
	// UnregisterClass releases its background brush.
	for _, obj := range []uintptr{w.fieldBrush, w.normal, w.bold, w.heading} {
		deleteObj.Call(obj)
	}
	active = nil
}

func (w *window) run() {
	w.create()
	defer w.dispose()
	w.running = true
	showWindow.Call(w.hwnd, 5)
	setFocus.Call(w.handle(w.focus()))
	user.NewProc("SetTimer").Call(w.hwnd, 1, 20, 0)
	var m message
	get := user.NewProc("GetMessageW")
	dialog := user.NewProc("IsDialogMessageW")
	translate := user.NewProc("TranslateMessage")
	dispatchMessage := user.NewProc("DispatchMessageW")
	for {
		n, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(n) <= 0 {
			break
		}
		if m.ID == wmKeyDown && (m.W == 13 || m.W == 27) {
			w.keyboard(m.W)
			continue
		}
		if handled, _, _ := dialog.Call(w.hwnd, uintptr(unsafe.Pointer(&m))); handled == 0 {
			translate.Call(uintptr(unsafe.Pointer(&m)))
			dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

func dispatch(hwnd, msg, wp, lp uintptr) uintptr {
	w := active
	switch msg {
	case wmCommand:
		id := wp & 0xffff
		if wp>>16 == 0 && w.controls[id] != nil && w.controls[id].button {
			w.click(id)
		}
		if wp>>16 == 0x300 && id == idPrefix {
			w.preview()
		}
		if wp>>16 == 0x100 || wp>>16 == 0x200 {
			invalidate.Call(hwnd, 0, 0)
		}
		return 0
	case wmRoots:
		w.loaded()
		return 0
	case wmPaint:
		if w.hwnd != 0 {
			w.paint()
			return 0
		}
	case wmTimer:
		w.hover()
		return 0
	case wmDrawItem:
		if c := w.controls[wp]; c != nil {
			w.drawButton(c)
			return 1
		}
	case wmCtlColorEdit, wmCtlColorButton, wmCtlColorStatic:
		for _, c := range w.controls {
			if c.handle != lp {
				continue
			}
			textColor.Call(wp, c.ink)
			if c.edit {
				bgColor.Call(wp, field)
				return w.fieldBrush
			}
			bgColor.Call(wp, background)
			return w.brush
		}
	case wmDestroy:
		if w.running {
			user.NewProc("PostQuitMessage").Call(0)
		}
		return 0
	}
	r, _, _ := user.NewProc("DefWindowProcW").Call(hwnd, msg, wp, lp)
	return r
}

func (s *surface) add(id uintptr, class, label string, style, font, ink uintptr, x, y, width, height int) *control {
	box := s.box(x, y, width, height)
	c := &control{label: label, ink: ink, box: box, button: class == "BUTTON", edit: class == "EDIT"}
	s.controls[id] = c
	if c.edit {
		box.Left += s.px(11)
		box.Top += s.px(9)
		box.Right -= s.px(10)
		box.Bottom -= s.px(6)
	}
	c.handle, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(label))), 0x50000000|style,
		uintptr(box.Left), uintptr(box.Top), uintptr(box.Right-box.Left), uintptr(box.Bottom-box.Top), s.hwnd, id, s.instance, 0)
	send.Call(c.handle, wmSetFont, font, 1)
	return c
}

func (s *surface) label(label string, font, ink uintptr, x, y, width, height int) {
	s.labels++
	s.add(100+s.labels, "STATIC", label, 0x80, font, ink, x, y, width, height)
}

func (s *surface) button(id uintptr, label string, x, y, width int, primary bool) {
	c := s.add(id, "BUTTON", label, 0x1000b, s.bold, foreground, x, y, width, 38)
	c.primary = primary
}

func (s *surface) edit(id uintptr, value string, x, y, width int) {
	s.add(id, "EDIT", value, 0x10080, s.normal, foreground, x, y, width, 38)
}

func (s *surface) handle(id uintptr) uintptr {
	if c := s.controls[id]; c != nil {
		return c.handle
	}
	return 0
}

func (s *surface) value(id uintptr) string {
	h := s.handle(id)
	if h == 0 {
		return ""
	}
	n, _, _ := user.NewProc("GetWindowTextLengthW").Call(h)
	buf := make([]uint16, n+1)
	getText.Call(h, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return windows.UTF16ToString(buf)
}

func (s *surface) update(id uintptr, label string) {
	if c := s.controls[id]; c != nil {
		c.label = label
		setText.Call(c.handle, uintptr(unsafe.Pointer(wide(label))))
	}
}

func (s *surface) paint() {
	var p paintInfo
	dc, _, _ := user.NewProc("BeginPaint").Call(s.hwnd, uintptr(unsafe.Pointer(&p)))
	fillRect.Call(dc, uintptr(unsafe.Pointer(&p.Area)), s.brush)
	rule, _, _ := createBrush.Call(line)
	for _, y := range []int{78, 489} {
		r := s.box(28, y, 596, 1)
		fillRect.Call(dc, uintptr(unsafe.Pointer(&r)), rule)
	}
	focus, _, _ := getFocus.Call()
	for _, c := range s.controls {
		if !c.edit {
			continue
		}
		r := c.box
		edge := uintptr(line)
		if c.handle == focus {
			edge = accent
		}
		s.round(dc, r, field, edge)
	}
	logo := s.box(28, 21, 36, 36)
	s.round(dc, logo, accent, accent)
	old, _, _ := selectObj.Call(dc, s.brush)
	triangle := [3]point{{s.px(42), s.px(31)}, {s.px(42), s.px(47)}, {s.px(54), s.px(39)}}
	gdi.NewProc("Polygon").Call(dc, uintptr(unsafe.Pointer(&triangle[0])), 3)
	selectObj.Call(dc, old)
	deleteObj.Call(rule)
	user.NewProc("EndPaint").Call(s.hwnd, uintptr(unsafe.Pointer(&p)))
}

func (s *surface) round(dc uintptr, r rect, fill, border uintptr) {
	brush, _, _ := createBrush.Call(fill)
	pen, _, _ := gdi.NewProc("CreatePen").Call(0, uintptr(s.px(1)), border)
	oldBrush, _, _ := selectObj.Call(dc, brush)
	oldPen, _, _ := selectObj.Call(dc, pen)
	radius := uintptr(s.px(14))
	gdi.NewProc("RoundRect").Call(dc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), radius, radius)
	selectObj.Call(dc, oldPen)
	selectObj.Call(dc, oldBrush)
	deleteObj.Call(pen)
	deleteObj.Call(brush)
}

func (s *surface) drawButton(c *control) {
	dc, _, _ := getDC.Call(c.handle)
	r := rect{Right: c.box.Right - c.box.Left, Bottom: c.box.Bottom - c.box.Top}
	fillRect.Call(dc, uintptr(unsafe.Pointer(&r)), s.brush)
	state, _, _ := send.Call(c.handle, 0xf2, 0, 0)
	fill, edge, ink := field+uintptr(c.level)*0x030303, uintptr(line), uintptr(foreground)
	if c.primary {
		fill, edge, ink = accent+uintptr(c.level)*0x040300, accent, background
	}
	if state&4 != 0 {
		fill -= 0x0b0b0b
	}
	if state&8 != 0 {
		edge = accent
		if c.primary {
			edge = foreground
		}
	}
	s.round(dc, r, fill, edge)
	old, _, _ := selectObj.Call(dc, s.bold)
	gdi.NewProc("SetBkMode").Call(dc, 1)
	textColor.Call(dc, ink)
	drawText.Call(dc, uintptr(unsafe.Pointer(wide(c.label))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), 0x825)
	selectObj.Call(dc, old)
	releaseDC.Call(c.handle, dc)
}

func (s *surface) hover() {
	var pt point
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	h, _, _ := user.NewProc("WindowFromPoint").Call(uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32)
	for _, c := range s.controls {
		if !c.button {
			continue
		}
		target := 0
		if h == c.handle {
			target = 7
		}
		if c.level == target {
			continue
		}
		if !s.animate {
			c.level = target
		} else if c.level < target {
			c.level++
		} else {
			c.level--
		}
		invalidate.Call(c.handle, 0, 0)
	}
}
