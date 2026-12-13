package server

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/webp"
)

// Check dimensions before decoding the full image. Both cover and thumbnail
// uploads keep the validated bytes unchanged.
func uploadedImage(data []byte) (image.Config, string, bool) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") ||
		cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16_000_000/cfg.Height {
		return cfg, format, false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return cfg, format, err == nil
}

// Only generated filenames are written into the catalog. Stage a new cover
// before the transaction and release the previous file only after commit.
func (s *Server) saveCover(dataURL string) (string, error) {
	const bad = fault("invalid_cover")
	header, payload, ok := strings.Cut(dataURL, ",")
	if !ok || header != "data:image/jpeg;base64" && header != "data:image/png;base64" {
		return "", bad
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) > 4<<20 {
		return "", bad
	}
	_, format, ok := uploadedImage(data)
	if !ok || header != "data:image/"+format+";base64" {
		return "", bad
	}
	file, err := os.CreateTemp(s.covers, "library-*."+format)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return "covers/" + filepath.Base(file.Name()), nil
}

func (s *Server) removeCover(path string) {
	if path != "" && path == "covers/"+filepath.Base(path) {
		_ = os.Remove(filepath.Join(s.covers, filepath.Base(path)))
	}
}

func (s *Server) cover(w http.ResponseWriter, r *http.Request) {
	var path string
	if id(r) == 0 {
		failure(w, invalid)
		return
	}
	err := s.db.QueryRow("SELECT cover_path FROM media_libraries WHERE id=? AND cover_path IS NOT NULL", id(r)).Scan(&path)
	if err != nil {
		failure(w, err)
		return
	}
	f, err := os.OpenInRoot(s.covers, filepath.Base(path))
	if err != nil {
		failure(w, sql.ErrNoRows)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		failure(w, sql.ErrNoRows)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
