package webui

import (
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

func NewHandler(api http.Handler, files fs.FS) (http.Handler, error) {
	index, err := fs.Stat(files, "index.html")
	if err != nil {
		return nil, fmt.Errorf("find frontend index: %w", err)
	}
	if !index.Mode().IsRegular() {
		return nil, fmt.Errorf("frontend index.html must be a regular file")
	}

	browserAPI := http.StripPrefix("/api", api)
	static := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasPrefix(path, "/api/"):
			browserAPI.ServeHTTP(w, r)
			return
		case path == "/":
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(path, "/assets/"):
			info, err := fs.Stat(files, strings.TrimPrefix(path, "/"))
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
		default:
			api.ServeHTTP(w, r)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		static.ServeHTTP(w, r)
	}), nil
}
