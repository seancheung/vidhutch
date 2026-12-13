package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"

	"vidhutch/launcher/internal/launch"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		// Package verification requires no network, registry access, or UI.
		r, err := launch.Parse([]string{"vidhutch://play?video_id=42&player=mpv&marker_id=7&server=http%3A%2F%2Fnas%3A8080"})
		if err != nil || r.MarkerID != 7 || r.Server != "http://nas:8080" || launch.Text("en", "title") == launch.Text("zh-CN", "title") {
			os.Exit(1)
		}
		return
	}
	runtime.LockOSThread()
	install, err := location()
	if err != nil {
		os.Exit(1)
	}
	settings, loadErr := install.load()
	form := &window{install: install, cfg: settings}
	form.registered, err = install.registered()
	if loadErr != nil {
		err = loadErr
	}
	if err == nil && len(os.Args) > 1 {
		request, parseErr := launch.Parse(os.Args[1:])
		err = parseErr
		if err == nil {
			form.request = request
			err = form.openVideo()
			if err == nil && !form.plan.Confirm {
				return
			}
		}
	}
	if err != nil {
		form.status = err.Error()
	}
	if form.plan.Confirm {
		form.page = pageTrust
	}
	form.run()
}

func (w *window) openVideo() error {
	if !w.cfg.FullTrust && w.cfg.Server == "" {
		return launch.ErrServer
	}
	w.player = w.cfg.MPV
	if w.request.Player == "vlc" {
		w.player = w.cfg.VLC
	}
	if !localPlayer(w.player, w.request.Player) {
		return launch.ErrPlayer
	}
	plan, err := launch.Resolve(context.Background(), w.cfg, w.request)
	if err != nil {
		return err
	}
	w.plan = plan
	if plan.Confirm {
		return nil
	}
	return w.play(plan.Target)
}

func (w *window) play(target string) error {
	// Direct process creation keeps the target separate from player arguments.
	cmd := exec.Command(w.player, w.request.Arguments(target, w.plan.StartMS)...)
	if cmd.Start() != nil {
		return errors.New("player_error")
	}
	_ = cmd.Process.Release()
	return nil
}
