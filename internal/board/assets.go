package board

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
)

//go:embed assets/*
var embeddedAssets embed.FS

type staticAsset struct {
	file        string
	contentType string
}

var staticRoutes = map[string]staticAsset{
	"/":                     {file: "assets/index.html", contentType: "text/html; charset=utf-8"},
	"/index.html":           {file: "assets/index.html", contentType: "text/html; charset=utf-8"},
	"/styles.css":           {file: "assets/styles.css", contentType: "text/css; charset=utf-8"},
	"/app.js":               {file: "assets/app.js", contentType: "application/javascript; charset=utf-8"},
	"/gif.js":               {file: "assets/gif.js", contentType: "application/javascript; charset=utf-8"},
	"/hive.js":              {file: "assets/hive.js", contentType: "application/javascript; charset=utf-8"},
	"/hive.css":             {file: "assets/hive.css", contentType: "text/css; charset=utf-8"},
	"/narrator_bootstrap.js": {file: "assets/narrator_bootstrap.js", contentType: "text/plain; charset=utf-8"},
}

type cachedAsset struct {
	data        []byte
	contentType string
	etag        string
}

func loadStaticAssets() map[string]cachedAsset {
	out := make(map[string]cachedAsset, len(staticRoutes))
	for route, meta := range staticRoutes {
		data, err := embeddedAssets.ReadFile(meta.file)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(data)
		out[route] = cachedAsset{
			data:        data,
			contentType: meta.contentType,
			etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
		}
	}
	return out
}

func serveStaticAsset(w http.ResponseWriter, r *http.Request, asset cachedAsset) {
	w.Header().Set("Content-Type", asset.contentType)
	w.Header().Set("ETag", asset.etag)
	w.Header().Set("Cache-Control", "no-cache")
	if r.Header.Get("If-None-Match") == asset.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(asset.data)
	}
}
