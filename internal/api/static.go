package api

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// staticHandler serves the built interface. A path that is not a file gets
// index.html so client-side routes survive a reload, except one that names a
// file (it has an extension): a missing asset must be a 404, not a page of
// HTML where a script was expected.
//
// The build writes every address in index.html as "./name", so one build
// serves under any base. The page is sent with each of them made absolute
// under base, and, under a base, a meta tag that tells the app its base.
// Nothing is inline, so the Content-Security-Policy is the same as at the root.
func staticHandler(static fs.FS, base string) http.Handler {
	index := indexPage(static, base)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(static, p); err != nil || st.IsDir() {
			if path.Ext(p) != "" {
				http.NotFound(w, r)
				return
			}
			p = "index.html"
		}
		switch {
		case p == "index.html":
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(p, "assets/"):
			// Built assets carry a content hash in their names.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if p == "index.html" && index != nil {
			http.ServeContent(w, r, p, time.Time{}, bytes.NewReader(index))
			return
		}
		serveFile(w, r, static, p)
	})
}

// indexPage is index.html made for base, or nil if there is none to read.
func indexPage(static fs.FS, base string) []byte {
	raw, err := fs.ReadFile(static, "index.html")
	if err != nil {
		return nil
	}
	page := bytes.ReplaceAll(raw, []byte(`="./`), []byte(`="`+base+`/`))
	if base != "" {
		meta := []byte(`<meta name="agos-base" content="` + base + `" />`)
		if i := bytes.Index(page, []byte("<head>")); i >= 0 {
			i += len("<head>")
			page = append(page[:i:i], append(meta, page[i:]...)...)
		}
	}
	return page
}

// serveFile is http.ServeFileFS without its redirect of /index.html to /.
func serveFile(w http.ResponseWriter, r *http.Request, static fs.FS, name string) {
	f, err := static.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Go's table of types has no entry for a web app manifest on every system,
	// and a browser installs only from one served as JSON.
	if path.Ext(name) == ".webmanifest" {
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		data, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "Something went wrong.", http.StatusInternalServerError)
			return
		}
		rs = bytes.NewReader(data)
	}
	http.ServeContent(w, r, name, st.ModTime(), rs)
}
