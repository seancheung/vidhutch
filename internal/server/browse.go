package server

import (
	"net/http"
	"net/url"

	"vidhutch/internal/queue"
)

func (s *Server) browse(r *http.Request) (any, error) {
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params) > 0 && (len(params) != 1 || len(params["dir"]) != 1) {
		return nil, invalid
	}
	dirs, files, err := s.queue.BrowseRoot(id(r), params.Get("dir"))
	return object{"directories": dirs, "files": files}, err
}

func (s *Server) candidate(r *http.Request) (any, error) {
	params, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(params) != 1 || len(params["path"]) != 1 {
		return nil, invalid
	}
	return s.queue.Preview(r.Context(), id(r), params.Get("path"))
}

func (s *Server) bind(r *http.Request) (any, error) {
	var b queue.Binding
	if body(r, &b) != nil || b.Root <= 0 {
		return nil, invalid
	}
	if err := s.queue.Bind(r.Context(), id(r), b); err != nil {
		return nil, err
	}
	return s.detail(r)
}
