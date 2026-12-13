package main

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"unsafe"

	"vidhutch/launcher/internal/launch"
)

func TestLocalSettings(t *testing.T) {
	dir := t.TempDir()
	i := installation{filepath.Join(dir, "data", "launcher.json"), filepath.Join(dir, "My Folder", "VidHutchLauncher.exe")}
	if i.command() != "\""+i.exe+"\" \"%1\"" {
		t.Fatal(i.command())
	}
	player := filepath.Join(dir, "mpv.exe")
	if err := os.WriteFile(player, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !localPlayer(player, "mpv") || localPlayer(player, "vlc") || localPlayer("mpv.exe", "mpv") || localPlayer(`\\nas\mpv.exe`, "mpv") || localPlayer(`\\?\C:\mpv.exe`, "mpv") {
		t.Fatal("bad executable check")
	}
	for _, s := range []launch.Settings{
		{Language: "zh-CN", Server: "http://nas:8080", MPV: player,
			Overrides: map[string]string{"http://nas:8080#2": "http"}, TrustedServers: map[string]bool{"http://nas:8080": true, "https://other": true}},
		{Language: "en", FullTrust: true, MPV: player, Overrides: map[string]string{}, TrustedServers: map[string]bool{}},
	} {
		if err := i.save(s); err != nil {
			t.Fatal(err)
		}
		next, err := i.load()
		if err != nil || !reflect.DeepEqual(next, s) {
			t.Fatal(next, err)
		}
	}
}

// Construct the real controls without showing a window or touching the registry.
func TestHiddenSetup(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w := window{cfg: launch.Settings{Language: "en", Server: "http://nas:8080", Overrides: make(map[string]string), TrustedServers: make(map[string]bool)}}
	w.create()
	defer w.dispose()
	defer destroyWindow.Call(w.hwnd)
	if visible, _, _ := user.NewProc("IsWindowVisible").Call(w.hwnd); visible != 0 {
		t.Fatal("unexpected visibility")
	}
	for _, c := range w.controls {
		if c.handle == 0 {
			t.Fatalf("missing control %q", c.label)
		}
	}
	dc, _, _ := getDC.Call(w.hwnd)
	defer releaseDC.Call(w.hwnd, dc)
	checkLayout := func() {
		t.Helper()
		for _, c := range w.controls {
			if c.edit || c.label == "" {
				continue
			}
			font, _, _ := send.Call(c.handle, 0x31, 0, 0) // WM_GETFONT
			old, _, _ := selectObj.Call(dc, font)
			bounds := rect{Right: c.box.Right - c.box.Left}
			flags := uintptr(0xC10) // DT_NOPREFIX | DT_CALCRECT | DT_WORDBREAK
			if c.button {
				flags = 0xC20 // DT_SINGLELINE
			}
			if c.handle == w.handle(idFullTrust) {
				bounds.Right -= w.px(20)
			}
			width := bounds.Right
			drawText.Call(dc, uintptr(unsafe.Pointer(wide(c.label))), ^uintptr(0), uintptr(unsafe.Pointer(&bounds)), flags)
			selectObj.Call(dc, old)
			if bounds.Bottom > c.box.Bottom-c.box.Top || bounds.Right > width {
				t.Errorf("control text does not fit at scale %.2f: %q", w.scale, c.label)
			}
		}
	}
	checkLayout()
	if brush := dispatch(w.hwnd, wmCtlColorEdit, dc, w.handle(idServer)); brush != w.fieldBrush {
		t.Fatal("wrong field brush")
	}
	if color, _, _ := gdi.NewProc("GetBkColor").Call(dc); color != field {
		t.Fatalf("field background %x", color)
	}
	if brush := dispatch(w.hwnd, wmCtlColorStatic, dc, w.handle(101)); brush != w.brush {
		t.Fatal("wrong label brush")
	}
	if color, _, _ := gdi.NewProc("GetBkColor").Call(dc); color != background {
		t.Fatalf("label background %x", color)
	}
	w.update(idMPV, "draft value")
	w.click(idChinese)
	checkLayout()
	if w.value(idSave) != launch.Text("zh-CN", "install") || w.value(idMPV) != "draft value" {
		t.Fatal("lost draft or wrong language")
	}
	checkFullTrust := func(enabled bool) {
		t.Helper()
		checked, _, _ := send.Call(w.handle(idFullTrust), 0xf0, 0, 0) // BM_GETCHECK
		if w.cfg.FullTrust != enabled || (checked == 1) != enabled || w.value(idFullTrust) != w.text("full_trust") {
			t.Fatal("incorrect full trust state")
		}
		for _, c := range w.controls {
			if c.label == w.text("full_trust_warning") && (c.ink == danger) == enabled {
				return
			}
		}
		t.Fatal("missing full trust warning")
	}
	checkFullTrust(false)
	w.update(idServer, "")
	w.click(idSave)
	if w.status != launch.ErrServer.Error() {
		t.Fatal("normal mode needs a server", w.status)
	}
	// All saves below use an invalid player, so the test cannot register a protocol.
	send.Call(w.handle(idFullTrust), 0xf5, 0, 0) // BM_CLICK
	checkFullTrust(true)
	checkLayout()
	w.click(idEnglish)
	checkLayout()
	checkFullTrust(true)
	w.click(idFolders)
	if w.status != launch.ErrServer.Error() || w.pending != nil {
		t.Fatal("editing folder mappings needs a server", w.status)
	}
	w.click(idSave)
	if w.status != launch.ErrPlayer.Error() || w.value(idMPV) != "draft value" {
		t.Fatal("full trust should allow a blank server but require a valid player", w.status)
	}
	w.update(idServer, "http://nas:8080")
	setFocus.Call(w.handle(idFullTrust))
	w.keyboard(13)
	checkFullTrust(false)
	if w.value(idServer) != "http://nas:8080" || w.value(idMPV) != "draft value" {
		t.Fatal("toggling full trust lost draft settings")
	}
	send.Call(w.handle(idFullTrust), wmKeyDown, ' ', 0)
	send.Call(w.handle(idFullTrust), 0x101, ' ', 0) // WM_KEYUP
	checkFullTrust(true)
	w.click(idFullTrust)
	checkFullTrust(false)
	loadFolders := func(roots ...launch.Root) {
		w.pending = make(chan rootResult, 1)
		w.pending <- rootResult{server: w.cfg.Server, roots: roots}
		w.loaded()
	}
	home := launch.Root{ID: 1, LibraryID: 8, Name: "Home", MountPath: "/media/home", Enabled: true, Available: true}
	travel := launch.Root{ID: 2, LibraryID: 9, Name: "Travel", MountPath: "/media/travel", Enabled: true}
	loadFolders(home, travel)
	checkFolderStatus := func(key, index string) {
		t.Helper()
		for _, language := range []uintptr{idChinese, idEnglish} {
			w.click(language)
			if got := w.value(idFolderStatus); got != w.text(key, "index", index, "total", "2") {
				t.Errorf("expected %s, got %q", key, got)
			}
			checkLayout()
		}
	}
	w.click(idCustom)
	const prefix = "  ftp://nas/path to/media  "
	w.update(idPrefix, prefix)
	checkLayout()
	w.click(idEnglish)
	checkLayout()
	if w.value(idPrefix) != prefix {
		t.Error("lost shared address")
	}
	if got := w.value(idExample); got != w.text("preview", "address", "ftp://nas/path%20to/media/clips/A%20%231%25.mkv") {
		t.Errorf("unexpected preview %q", got)
	}
	w.click(idNext)
	checkFolderStatus("folder_unavailable", "2")
	w.click(idHTTP)
	w.click(idApply)
	if w.cfg.Overrides[launch.Key(w.cfg.Server, 1)] != "ftp://nas/path%20to/media" || w.cfg.Overrides[launch.Key(w.cfg.Server, 2)] != "http" {
		t.Fatal(w.cfg.Overrides)
	}
	// A library move and a different listing order must keep each folder's own choice.
	home.LibraryID = travel.LibraryID
	travel.Available, travel.Enabled = true, false
	loadFolders(travel, home)
	checkFolderStatus("folder_disabled", "1")
	if w.mode != idHTTP {
		t.Error("lost HTTP override")
	}
	w.click(idNext)
	if w.mode != idCustom || w.value(idPrefix) != "ftp://nas/path%20to/media" {
		t.Error("lost folder override after library move")
	}
	const localPrefix = "file:///D:/My%20Videos/%E6%97%85%E8%A1%8C"
	const localFolder = `D:\My Videos\旅行`
	w.update(idPrefix, "file:///D:/My Videos/旅行")
	for _, language := range []uintptr{idChinese, idEnglish} {
		w.click(language)
		checkLayout()
		if got := w.value(idExample); got != w.text("preview", "address", localFolder+`\clips\A #1%.mkv`) {
			t.Errorf("unexpected local preview %q", got)
		}
	}
	w.click(idApply)
	if got := w.cfg.Overrides[launch.Key(w.cfg.Server, home.ID)]; got != localPrefix {
		t.Fatalf("unexpected local override %q", got)
	}
	w.page = pageTrust
	w.plan.Server = "https://nas:8443/library"
	w.status = ""
	for _, language := range []uintptr{idEnglish, idChinese} {
		w.click(language)
		checkLayout()
		if w.value(idServer) != w.plan.Server || w.value(idOnce) != w.text("once") || w.value(idTrust) != w.text("trust") {
			t.Error("server trust prompt")
		}
		var warning bool
		for _, c := range w.controls {
			if c.label == w.text("share_warning") {
				warning = true
			}
		}
		if !warning {
			t.Error("missing network credentials warning")
		}
	}
	// The empty player prevents process creation after the confirmation step.
	w.install.path = filepath.Join(t.TempDir(), "launcher.json")
	w.click(idOnce)
	if _, err := os.Stat(w.install.path); !os.IsNotExist(err) || len(w.cfg.TrustedServers) != 0 {
		t.Fatal("one-time HTTP saved a trust decision")
	}
	w.page = pageTrust
	w.render()
	w.click(idTrust)
	saved, err := w.install.load()
	if err != nil || len(saved.TrustedServers) != 1 || !saved.TrustedServers[w.plan.Server] || saved.FullTrust {
		t.Fatal("expected approval for the displayed server only", saved, err)
	}
}
