package main

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

var downloadTypes = map[string]string{
	"signal-pebble.pbw": "application/octet-stream",
	"signal-pebble.apk": "application/vnd.android.package-archive",
}

func (b *Bridge) downloads() []string {
	out := []string{}
	for name := range downloadTypes {
		if _, err := os.Stat(filepath.Join(b.cfg.Downloads, name)); err == nil {
			out = append(out, name)
		}
	}
	return out
}

func (b *Bridge) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	kind, ok := downloadTypes[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(b.cfg.Downloads, name)
	info, err := os.Stat(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Anybody may ask, so nothing is put into memory for each request
	var content io.ReadSeeker
	if name == "signal-pebble.pbw" {
		data, err := b.watchApp(path, info)
		if err != nil {
			b.fail(w, r, err)
			return
		}
		content = bytes.NewReader(data)
	} else {
		f, err := os.Open(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		content = f
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(w, r, name, info.ModTime(), content)
}

// serverPlaceholder stands in the watch app's phone code where this bridge's address belongs.
const serverPlaceholder = "https://bridge.invalid"

// watchApp makes the app with this bridge's address once, and again when the file has changed.
func (b *Bridge) watchApp(path string, info os.FileInfo) ([]byte, error) {
	b.app.Lock()
	defer b.app.Unlock()
	if b.app.made == nil || !b.app.from.Equal(info.ModTime()) {
		original, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		made, err := withAddress(original, b.cfg.BaseURL.String())
		if err != nil {
			return nil, err
		}
		b.app.made, b.app.from = made, info.ModTime()
	}
	return b.app.made, nil
}

// withAddress puts this bridge's address into the watch app, so that nobody has to type it.
func withAddress(pbw []byte, address string) ([]byte, error) {
	in, err := zip.NewReader(bytes.NewReader(pbw), int64(len(pbw)))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	out := zip.NewWriter(&buf)
	for _, f := range in.File {
		rd, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rd)
		_ = rd.Close()
		if err != nil {
			return nil, err
		}
		if filepath.Ext(f.Name) == ".js" {
			data = bytes.ReplaceAll(data, []byte(serverPlaceholder), []byte(address))
		}
		wr, err := out.CreateHeader(&zip.FileHeader{Name: f.Name, Method: f.Method, Modified: f.Modified})
		if err != nil {
			return nil, err
		}
		if _, err = wr.Write(data); err != nil {
			return nil, err
		}
	}
	if err = out.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
