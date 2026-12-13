package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"vidhutch/launcher/internal/launch"
)

const (
	schemeKey  = `Software\Classes\vidhutch`
	commandKey = `shell\open\command`
)

var (
	errSetup    = errors.New("setup_error")
	errConflict = errors.New("conflict")
	errRead     = errors.New("read_error")
)

type installation struct {
	path, exe string
}

func location() (installation, error) {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return installation{}, errSetup
	}
	return installation{
		filepath.Join(dir, "VidHutch", "launcher.json"),
		filepath.Join(dir, "Programs", "VidHutch", "VidHutchLauncher.exe"),
	}, nil
}

func localPlayer(path, player string) bool {
	// Only paths selected on this machine may be executed. Reject UNC and
	// device paths before calling os.Stat to avoid opening network shares.
	if len(filepath.VolumeName(path)) != 2 || !filepath.IsAbs(path) ||
		!strings.EqualFold(filepath.Base(path), player+".exe") {
		return false
	}
	f, err := os.Stat(path)
	return err == nil && f.Mode().IsRegular()
}

func detectPlayer(player string) string {
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		for _, folder := range []string{"mpv", `VideoLAN\VLC`, `Programs\mpv`} {
			path := filepath.Join(os.Getenv(env), folder, player+".exe")
			if localPlayer(path, player) {
				return path
			}
		}
	}
	return ""
}

func (i installation) load() (launch.Settings, error) {
	var cfg launch.Settings
	var failure error
	b, err := os.ReadFile(i.path)
	if errors.Is(err, os.ErrNotExist) {
		cfg.MPV = detectPlayer("mpv")
		cfg.VLC = detectPlayer("vlc")
	} else if err != nil || json.Unmarshal(b, &cfg) != nil {
		failure = errRead
		cfg = launch.Settings{}
	}
	if cfg.Overrides == nil {
		cfg.Overrides = make(map[string]string)
	}
	if cfg.TrustedServers == nil {
		cfg.TrustedServers = make(map[string]bool)
	}
	languages, _ := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	cfg.Language = launch.Language(cfg.Language, languages...)
	return cfg, failure
}

func atomicCopy(path string, source io.Reader) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errSetup
	}
	tmp, err := os.CreateTemp(dir, ".vidhutch-*")
	if err != nil {
		return errSetup
	}
	defer os.Remove(tmp.Name())
	_, writeErr := io.Copy(tmp, source)
	if tmp.Close() != nil || writeErr != nil || os.Rename(tmp.Name(), path) != nil {
		return errSetup
	}
	return nil
}

func (i installation) save(cfg launch.Settings) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return errSetup
	}
	return atomicCopy(i.path, strings.NewReader(string(b)))
}

func (i installation) command() string {
	return fmt.Sprintf(`"%s" "%%1"`, i.exe)
}

// Verify ownership before modifying or removing an existing protocol.
func (i installation) registered() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, schemeKey, registry.READ)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, errSetup
	}
	defer key.Close()
	cmd, err := registry.OpenKey(key, commandKey, registry.READ)
	if err != nil {
		return false, errConflict
	}
	defer cmd.Close()
	value, _, err := cmd.GetStringValue("")
	if err != nil || !strings.EqualFold(i.command(), value) {
		return false, errConflict
	}
	return true, nil
}

func (i installation) install(cfg launch.Settings) error {
	if _, err := i.registered(); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return errSetup
	}
	if !strings.EqualFold(self, i.exe) {
		source, err := os.Open(self)
		if err != nil {
			return errSetup
		}
		defer source.Close()
		if err := atomicCopy(i.exe, source); err != nil {
			return err
		}
	}
	if err := i.save(cfg); err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, schemeKey, registry.WRITE)
	if err != nil {
		return errSetup
	}
	defer key.Close()
	cmd, _, err := registry.CreateKey(key, commandKey, registry.WRITE)
	if err != nil {
		return errSetup
	}
	defer cmd.Close()
	if cmd.SetStringValue("", i.command()) != nil ||
		key.SetStringValue("", "URL:VidHutch") != nil ||
		key.SetStringValue("URL Protocol", "") != nil {
		return errSetup
	}
	return nil
}

func (i installation) unregister() error {
	owned, err := i.registered()
	if err != nil || !owned {
		return err
	}
	for _, sub := range []string{`\shell\open\command`, `\shell\open`, `\shell`, ""} {
		if err := registry.DeleteKey(registry.CURRENT_USER, schemeKey+sub); err != nil {
			return errSetup
		}
	}
	return nil
}
