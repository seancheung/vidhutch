package main

import (
	"context"
	"maps"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"vidhutch/launcher/internal/launch"
	"vidhutch/launcher/share"
)

const (
	pageSetup = iota
	pageFolders
	pageTrust
)

const (
	idEnglish uintptr = iota + 10
	idChinese
	idServer
	idFolders
	idFullTrust
	idMPV
	idVLC
	idBrowseMPV
	idBrowseVLC
	idUnregister
	idClose
	idSave
	idPrevious
	idNext
	idFollow
	idHTTP
	idCustom
	idPrefix
	idExample
	idFolderStatus
	idBack
	idApply
	idTrust
	idOnce
)

type rootResult struct {
	roots  []launch.Root
	server string
	err    error
}

type window struct {
	surface
	install    installation
	cfg        launch.Settings
	registered bool
	page       int
	status     string
	request    launch.Request
	player     string
	plan       launch.Plan
	pending    chan rootResult
	roots      []launch.Root
	index      int
	drafts     map[string]string
	mode       uintptr
	prefix     string
}

func (w *window) text(key string, pairs ...string) string {
	return launch.Text(w.cfg.Language, key, pairs...)
}

func (w *window) focus() uintptr {
	switch w.page {
	case pageTrust:
		return idClose
	case pageFolders:
		return w.mode
	default:
		return idServer
	}
}

func (w *window) render() {
	visible, _, _ := user.NewProc("IsWindowVisible").Call(w.hwnd)
	if visible != 0 {
		send.Call(w.hwnd, 11, 0, 0) // WM_SETREDRAW
	}
	for _, c := range w.controls {
		destroyWindow.Call(c.handle)
	}
	w.controls = make(map[uintptr]*control)
	w.labels = 0
	setText.Call(w.hwnd, uintptr(unsafe.Pointer(wide(w.text("title")))))
	w.label(w.text("title"), w.heading, foreground, 76, 23, 320, 36)
	w.button(idEnglish, launch.Text("en", "language"), 420, 20, 98, w.cfg.Language == "en")
	w.button(idChinese, launch.Text("zh-CN", "language"), 526, 20, 98, w.cfg.Language == "zh-CN")
	switch w.page {
	case pageSetup:
		w.setupControls()
	case pageFolders:
		w.folderControls()
	case pageTrust:
		w.trustControls()
	}
	if w.status != "" {
		ink := uintptr(danger)
		switch w.status {
		case "installed", "unregistered", "applied":
			ink = accent
		case "install_hint", "folder_hint", "loading":
			ink = muted
		}
		w.label(w.text(w.status), w.normal, ink, 28, 433, 596, 49)
	}
	if visible != 0 {
		send.Call(w.hwnd, 11, 1, 0)
		user.NewProc("RedrawWindow").Call(w.hwnd, 0, 0, 0x485)
		setFocus.Call(w.handle(w.focus()))
	}
}

func (w *window) setupControls() {
	server, hint, warning := "server", "server_hint", uintptr(muted)
	if w.cfg.FullTrust {
		server, hint, warning = "server_optional", "server_optional_hint", danger
	}
	w.label(w.text(server), w.bold, foreground, 28, 90, 596, 24)
	w.edit(idServer, w.cfg.Server, 28, 116, 462)
	title := "folders"
	if w.pending != nil {
		title = "loading"
	}
	w.button(idFolders, w.text(title), 502, 116, 122, false)
	w.label(w.text(hint), w.normal, muted, 28, 159, 596, 23)
	// BS_CHECKBOX lets mouse, Space and Enter share the same click handler.
	check := w.add(idFullTrust, "BUTTON", w.text("full_trust"), 0x10002, w.bold, foreground, 28, 190, 126, 28)
	if w.cfg.FullTrust {
		send.Call(check.handle, 0xf1, 1, 0) // BM_SETCHECK, BST_CHECKED
	}
	w.label(w.text("full_trust_warning"), w.normal, warning, 164, 184, 460, 45)
	w.label(w.text("mpv"), w.bold, foreground, 28, 234, 596, 24)
	w.edit(idMPV, w.cfg.MPV, 28, 260, 462)
	w.button(idBrowseMPV, w.text("browse"), 502, 260, 122, false)
	w.label(w.text("vlc"), w.bold, foreground, 28, 308, 596, 24)
	w.edit(idVLC, w.cfg.VLC, 28, 334, 462)
	w.button(idBrowseVLC, w.text("browse"), 502, 334, 122, false)
	w.label(w.text("player_hint"), w.normal, muted, 28, 382, 596, 44)
	action := "install"
	if w.registered {
		w.button(idUnregister, w.text("unregister"), 28, 508, 166, false)
		action = "save"
	} else if w.status == "" {
		w.status = "install_hint"
	}
	w.button(idClose, w.text("close"), 300, 508, 120, false)
	w.button(idSave, w.text(action), 432, 508, 192, true)
}

func (w *window) trustControls() {
	w.label(w.text("confirm"), w.heading, foreground, 28, 108, 596, 38)
	w.label(w.text("confirm_hint"), w.normal, foreground, 28, 162, 596, 52)
	w.add(idServer, "EDIT", w.plan.Server, 0x10844, w.normal, accent, 28, 226, 596, 84)
	w.label(w.text("share_warning"), w.normal, muted, 28, 334, 596, 92)
	w.button(idClose, w.text("back"), 28, 508, 124, false)
	w.button(idOnce, w.text("once"), 242, 508, 180, false)
	w.button(idTrust, w.text("trust"), 434, 508, 190, true)
}

func (w *window) folderControls() {
	r := w.roots[w.index]
	title, ink := "folder", uintptr(muted)
	if !r.Available {
		title, ink = "folder_unavailable", danger
	} else if !r.Enabled {
		title = "folder_disabled"
	}
	label := w.text(title, "index", strconv.Itoa(w.index+1), "total", strconv.Itoa(len(w.roots)))
	w.add(idFolderStatus, "STATIC", label, 0x80, w.bold, ink, 28, 101, 348, 26)
	if len(w.roots) > 1 {
		w.button(idPrevious, w.text("previous"), 386, 95, 114, false)
		w.button(idNext, w.text("next"), 510, 95, 114, false)
	}
	name := r.Name
	if r.MountPath != "" {
		name += "    " + r.MountPath
	}
	w.label(name, w.bold, foreground, 28, 149, 596, 26)
	target := r.Prefix
	if target == "" {
		target = "HTTP"
	} else if local, err := share.LocalPath(target); err == nil {
		target = local
	}
	w.label(w.text("default", "target", target), w.normal, muted, 28, 180, 596, 40)
	w.button(idFollow, w.text("follow"), 28, 229, 192, w.mode == idFollow)
	w.button(idHTTP, w.text("http"), 230, 229, 192, w.mode == idHTTP)
	w.button(idCustom, w.text("custom"), 432, 229, 192, w.mode == idCustom)
	if w.mode == idCustom {
		w.label(w.text("prefix"), w.bold, foreground, 28, 287, 596, 24)
		w.edit(idPrefix, w.prefix, 28, 314, 596)
	}
	w.add(idExample, "STATIC", "", 0x80, w.normal, muted, 28, 365, 596, 56)
	w.preview()
	if w.status == "" {
		w.status = "folder_hint"
	}
	w.button(idBack, w.text("back"), 300, 508, 120, false)
	w.button(idApply, w.text("apply"), 432, 508, 192, true)
}

func (w *window) preview() {
	if w.page != pageFolders || w.handle(idExample) == 0 {
		return
	}
	prefix := w.roots[w.index].Prefix
	if w.mode == idCustom {
		prefix = strings.TrimSpace(w.value(idPrefix))
	}
	if w.mode == idHTTP {
		prefix = ""
	}
	target := w.cfg.Server + "/api/videos/42/file"
	if prefix != "" || w.mode == idCustom {
		uri, err := share.Join(prefix, "clips/A #1%.mkv")
		if err == nil && strings.HasPrefix(uri, "file://") {
			uri, err = share.LocalPath(uri)
		}
		if err != nil {
			w.update(idExample, w.text("invalid_share"))
			return
		}
		target = uri
	}
	w.update(idExample, w.text("preview", "address", target))
}

func (w *window) capture() {
	if w.page == pageSetup {
		w.cfg.Server = w.value(idServer)
		w.cfg.MPV = w.value(idMPV)
		w.cfg.VLC = w.value(idVLC)
	}
	if w.page == pageFolders && w.mode == idCustom {
		w.prefix = w.value(idPrefix)
	}
}

func (w *window) keyboard(key uintptr) {
	if key == 27 {
		if w.page == pageFolders {
			w.click(idBack)
		} else {
			w.click(idClose)
		}
		return
	}
	h, _, _ := getFocus.Call()
	for id, c := range w.controls {
		if h == c.handle && c.button {
			w.click(id)
			return
		}
	}
	if w.page == pageSetup {
		w.click(idSave)
	} else if w.page == pageFolders {
		w.click(idApply)
	}
}

func (w *window) click(id uintptr) {
	w.capture()
	if id == idClose {
		destroyWindow.Call(w.hwnd)
		return
	}
	if id == idEnglish || id == idChinese {
		w.cfg.Language = "en"
		if id == idChinese {
			w.cfg.Language = "zh-CN"
		}
		w.render()
		setFocus.Call(w.handle(id))
		return
	}
	w.status = ""
	var err error
	switch w.page {
	case pageSetup:
		err = w.setupClick(id)
	case pageFolders:
		err = w.folderClick(id)
	case pageTrust:
		target := w.plan.FileURL
		if id == idTrust {
			target = w.plan.Target
			w.cfg.TrustedServers[w.plan.Server] = true
			err = w.install.save(w.cfg)
		}
		if err == nil {
			err = w.play(target)
		}
		if err == nil {
			destroyWindow.Call(w.hwnd)
			return
		}
		w.page = pageSetup
	}
	if err != nil {
		w.status = err.Error()
	}
	w.render()
	if id == idFullTrust {
		setFocus.Call(w.handle(idFullTrust))
	}
}

func (w *window) setupClick(id uintptr) error {
	switch id {
	case idFullTrust:
		w.cfg.FullTrust = !w.cfg.FullTrust
	case idBrowseMPV, idBrowseVLC:
		if id == idBrowseMPV {
			w.cfg.MPV = w.browse("mpv", w.cfg.MPV)
		} else {
			w.cfg.VLC = w.browse("vlc", w.cfg.VLC)
		}
	case idUnregister:
		if err := w.install.unregister(); err != nil {
			return err
		}
		w.status = "unregistered"
		w.registered = false
	case idFolders, idSave:
		server := strings.TrimSpace(w.cfg.Server)
		if server != "" || !w.cfg.FullTrust || id == idFolders {
			var err error
			server, err = launch.Server(server)
			if err != nil {
				return err
			}
		}
		w.cfg.Server = server
		if id == idFolders {
			if w.pending != nil {
				return nil
			}
			result := make(chan rootResult, 1)
			w.pending = result
			hwnd := w.hwnd
			go func() {
				roots, err := launch.Roots(context.Background(), server)
				result <- rootResult{roots, server, err}
				post.Call(hwnd, wmRoots, 0, 0)
			}()
			return nil
		}
		w.cfg.MPV = strings.TrimSpace(w.cfg.MPV)
		w.cfg.VLC = strings.TrimSpace(w.cfg.VLC)
		if w.cfg.MPV == "" && w.cfg.VLC == "" ||
			w.cfg.MPV != "" && !localPlayer(w.cfg.MPV, "mpv") ||
			w.cfg.VLC != "" && !localPlayer(w.cfg.VLC, "vlc") {
			return launch.ErrPlayer
		}
		if err := w.install.install(w.cfg); err != nil {
			return err
		}
		w.registered = true
		w.status = "installed"
	}
	return nil
}

func (w *window) loaded() {
	select {
	case result := <-w.pending:
		w.pending = nil
		w.capture()
		if w.cfg.Server == result.server {
			if result.err != nil {
				w.status = result.err.Error()
			} else {
				w.roots = result.roots
				w.page = pageFolders
				w.drafts = maps.Clone(w.cfg.Overrides)
				w.selectRoot(0)
			}
		}
		w.render()
	default:
	}
}

func (w *window) rootKey() string {
	return launch.Key(w.cfg.Server, w.roots[w.index].ID)
}

func (w *window) selectRoot(index int) {
	w.index = index
	w.prefix = ""
	w.status = ""
	switch override := w.drafts[w.rootKey()]; override {
	case "":
		w.mode = idFollow
	case "http":
		w.mode = idHTTP
	default:
		w.mode = idCustom
		w.prefix = override
	}
}

func (w *window) folderClick(id uintptr) error {
	switch id {
	case idCustom, idHTTP, idFollow:
		w.mode = id
	case idBack:
		w.page = pageSetup
	case idPrevious, idNext, idApply:
		key := w.rootKey()
		switch w.mode {
		case idFollow:
			delete(w.drafts, key)
		case idHTTP:
			w.drafts[key] = "http"
		case idCustom:
			value, err := share.Normalize(strings.TrimSpace(w.prefix))
			if err != nil || value == "" {
				return launch.ErrShare
			}
			w.drafts[key] = value
		}
		if id == idApply {
			w.cfg.Overrides = w.drafts
			w.page = pageSetup
			w.status = "applied"
		} else {
			delta := 1
			if id == idPrevious {
				delta = -1
			}
			w.selectRoot((w.index + delta + len(w.roots)) % len(w.roots))
		}
	}
	return nil
}

// OPENFILENAMEW for the Windows file chooser. The picker is restricted to the
// selected executable, and its result is checked again before process creation.
type fileDialog struct {
	Size                           uint32
	Owner, Instance                uintptr
	Filter, CustomFilter           *uint16
	MaxCustom, FilterIndex         uint32
	File                           *uint16
	MaxFile                        uint32
	FileTitle                      *uint16
	MaxTitle                       uint32
	InitialDir, Title              *uint16
	Flags                          uint32
	Offset, Extension              uint16
	DefaultExt                     *uint16
	Data, Hook, Template, Reserved uintptr
	Reserved2, FlagsEx             uint32
}

func (w *window) browse(player, current string) string {
	filter := append(windows.StringToUTF16(player+".exe"), windows.StringToUTF16(player+".exe")...)
	filter = append(filter, 0)
	buf := make([]uint16, 32768)
	d := fileDialog{Owner: w.hwnd, Filter: &filter[0], FilterIndex: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: wide(w.text(player)), Flags: 0x8180c}
	d.Size = uint32(unsafe.Sizeof(d))
	ok, _, _ := windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&d)))
	if ok == 0 {
		return current
	}
	return windows.UTF16ToString(buf)
}
