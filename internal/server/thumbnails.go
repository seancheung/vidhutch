package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"vidhutch/internal/queue"
)

// A submitted configuration replaces the entire set. Zero offsets and false
// switches are valid, so distinguish them from missing or null fields.
type thumbnailInput struct {
	value *queue.ThumbnailSettings
}

func (in *thumbnailInput) UnmarshalJSON(data []byte) error {
	var p struct {
		queue.ThumbnailSettings
		FilterBlackFrames  *bool `json:"filter_black_frames"`
		DeduplicateSimilar *bool `json:"deduplicate_similar"`
	}
	p.StartOffset, p.EndOffset = -1, -1
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&p) != nil || p.FilterBlackFrames == nil || p.DeduplicateSimilar == nil {
		return invalid
	}
	p.ThumbnailSettings.FilterBlackFrames = *p.FilterBlackFrames
	p.ThumbnailSettings.DeduplicateSimilar = *p.DeduplicateSimilar
	if !p.Valid() {
		return invalid
	}
	in.value = &p.ThumbnailSettings
	return nil
}

func (s *Server) generateMissing(r *http.Request) (any, error) {
	if !noParameters(r) {
		return nil, invalid
	}
	ids, err := s.queue.GenerateMissing(id(r))
	return object{"ids": ids}, err
}

func (s *Server) clearThumbnails(r *http.Request) (any, error) {
	if !noParameters(r) {
		return nil, invalid
	}
	return nil, s.queue.ClearThumbnails(id(r))
}

func (s *Server) generateThumbnail(r *http.Request) (any, error) {
	var in struct {
		Settings thumbnailInput `json:"settings"`
		Position *int64         `json:"position_ms"`
	}
	if body(r, &in) != nil || (in.Settings.value == nil) == (in.Position == nil) {
		return nil, invalid
	}
	job, err := s.queue.GenerateThumbnail(id(r), in.Settings.value, in.Position)
	return object{"id": job}, err
}

func (s *Server) uploadThumbnail(r *http.Request) (any, error) {
	const bad = fault("invalid_thumbnail")
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, bad
	}
	cfg, format, ok := uploadedImage(data)
	if !ok {
		return nil, bad
	}
	return nil, s.queue.UploadThumbnail(id(r), data, format, cfg.Width, cfg.Height)
}
