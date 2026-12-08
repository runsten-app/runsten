// Package web serves runsten-web: the front end's build (a single-page application) and,
// at the same origin, a relay to runsten-api for /api/, /auth/ and the OAuth metadata
// under /.well-known/. Being the same origin
// is what lets the session cookie and CrossOriginProtection work unchanged.
//
// It holds no session, secret or data: requests to runsten-api pass through.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"
	"time"

	"runsten/internal/platform/httpserver"
	"runsten/internal/platform/maptiles"
)

// Placeholders of web/index.html, filled by the server.
var (
	baseTag  = []byte(`<base href="/" />`)
	nonceTag = []byte(`<meta name="csp-nonce" content="" />`)
)

// csp allows only the app's own files, and the map tiles' origin when the instance has
// one: in img-src for raster tiles, in connect-src for a PMTiles file, which the browser
// reads by range requests. Vuetify writes its theme into a <style> element: it carries
// the per-response nonce, which the front end reads from the csp-nonce meta.
const csp = "default-src 'none'; script-src 'self'; style-src 'self' 'nonce-%s'; img-src 'self' data:%s; " +
	"connect-src 'self'%s; font-src 'self'; manifest-src 'self'; base-uri 'self'; form-action 'self'; " +
	"frame-ancestors 'none'"

// MapTiles are where the maps' tiles come from, and the attribution their provider
// requires: the browser fetches them itself, from their origin, which the CSP allows.
type MapTiles = maptiles.Tiles

// relayed are the path prefixes that belong to runsten-api: its JSON API, the Volvo ID
// flow, whose callback is registered on the host users open (this one), and the OAuth
// metadata of a protected resource (RFC 9728) and of an authorization server (RFC
// 8414), which a client looks for at the root of that host. runsten-api answers 404 to
// these as long as it serves neither.
var relayed = []string{
	"/api/", "/auth/",
	"/.well-known/oauth-protected-resource", "/.well-known/oauth-authorization-server",
}

// apiWait bounds the wait for runsten-api's response headers, counted from the request's
// arrival, its sending to runsten-api included: a runsten-api that never answers (a
// router in front of it that drops the request, a stuck handler) becomes a 504 the
// client can retry, instead of a request left open until the client gives up, which
// also holds the shutdown. Counted from the arrival, as runsten-web's 30 s write
// timeout is, it leaves 5 s to send the 504, whatever the request took to come; past
// those 30 s runsten-api could not answer either, its own write timeout being the same.
// It stays above the longest wait of runsten-api's handlers on a third party (20 s).
// The long uploads wait for the import to end, without this bound (answerWithin).
const apiWait = 25 * time.Second

// errNoAnswer cancels a relayed request whose response headers did not come within the wait.
var errNoAnswer = errors.New("runsten-api did not answer in time")

// answerKey holds, in a relayed request's context, the timer of its wait for the headers.
type answerKey struct{}

// uploadIdle is how long the sender of a long upload may pause, as runsten-api allows.
const uploadIdle = time.Minute

// longUpload tells the requests that send a file too large for the server's deadlines:
// TeslaMate's backup, AAOS Logging's export, the Volkswagen group's.
func longUpload(r *http.Request) bool {
	return r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/vehicles/") &&
		(strings.HasSuffix(r.URL.Path, "/imports/teslamate") || strings.HasSuffix(r.URL.Path, "/imports/aaos_logging") ||
			strings.HasSuffix(r.URL.Path, "/imports/vw_data_act"))
}

// Config configures the handler.
type Config struct {
	Files    fs.FS     // the build: index.html and assets/
	API      *url.URL  // runsten-api
	BasePath string    // public prefix of the site behind a reverse proxy, "/" by default
	Rand     io.Reader // nonces; crypto/rand when nil
	Log      *slog.Logger
	// APIHost sends runsten-api the host of its own URL rather than the browser's, which
	// stays in X-Forwarded-Host: for a platform that routes requests by Host, where
	// runsten-api is another site (as on some serverless container platforms). runsten-api's
	// CrossOriginProtection then trusts Sec-Fetch-Site alone: a browser that sends
	// Origin without it is refused its unsafe requests.
	APIHost bool
	// Map shows maps with these tiles; nil: no map, nothing fetched from a third party.
	Map *MapTiles
	// NoIndex asks search engines to keep every response out of their index, relayed
	// ones included: for an instance reachable from the internet that should not be found.
	NoIndex bool
}

type server struct {
	files  fs.FS
	index  [][]byte // index.html split around the nonce
	imgSrc string   // the raster tiles' origin, with its leading space, for the CSP
	conSrc string   // the PMTiles file's origin, likewise
	meta   []byte   // the map's metas, after the nonce's
	noIdx  bool     // X-Robots-Tag on every response
	proxy  *httputil.ReverseProxy
	wait   time.Duration // apiWait, shorter in the tests
	rand   io.Reader
	log    *slog.Logger
}

// New checks the build and returns the handler.
func New(cfg Config) (http.Handler, error) {
	base, err := basePath(cfg.BasePath)
	if err != nil {
		return nil, err
	}
	page, err := fs.ReadFile(cfg.Files, "index.html")
	if err != nil {
		return nil, fmt.Errorf("reading the build: %w", err)
	}
	if bytes.Count(page, baseTag) != 1 || bytes.Count(page, nonceTag) != 1 {
		return nil, errors.New("index.html: expected one base and one csp-nonce placeholder")
	}
	page = bytes.Replace(page, baseTag, fmt.Appendf(nil, `<base href="%s" />`, base), 1)
	s := &server{
		files: cfg.Files,
		index: bytes.SplitN(page, nonceTag, 2),
		rand:  cfg.Rand,
		log:   cfg.Log,
		noIdx: cfg.NoIndex,
		wait:  apiWait,
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	if m := cfg.Map; m != nil {
		origin, err := m.Origin()
		if err != nil {
			return nil, fmt.Errorf("checking the map tiles: %w", err)
		}
		if m.Vector() {
			s.conSrc = " " + origin
		} else {
			s.imgSrc = " " + origin
		}
		s.meta = fmt.Appendf(nil, `<meta name="map-tiles" content="%s" /><meta name="map-attribution" content="%s" />`,
			html.EscapeString(m.URL), html.EscapeString(m.Attribution))
	}
	api, apiHost := cfg.API, cfg.APIHost
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(api)
			// runsten-api compares the Origin of unsafe requests with Host
			// (CrossOriginProtection): it must see the host the browser used.
			if !apiHost {
				r.Out.Host = r.In.Host
			}
			r.SetXForwarded()
		},
		// The headers came: the wait is over, the body is relayed as long as it takes.
		ModifyResponse: func(resp *http.Response) error {
			if t, ok := resp.Request.Context().Value(answerKey{}).(*time.Timer); ok {
				t.Stop()
			}
			return nil
		},
		ErrorHandler: s.unavailable,
	}
	return s, nil
}

// answerWithin relays r, canceled if runsten-api's response headers have not come
// within the wait, counted from now.
func (s *server) answerWithin(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	timer := time.AfterFunc(s.wait, func() { cancel(errNoAnswer) })
	defer timer.Stop()
	s.proxy.ServeHTTP(w, r.WithContext(context.WithValue(ctx, answerKey{}, timer)))
}

// basePath validates the public prefix: an absolute path, ending with a slash.
func basePath(p string) (string, error) {
	if p == "" {
		return "/", nil
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	// It goes into an HTML attribute: no quote nor markup, and nothing to resolve.
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, `"'<>&?# `) || p != "/" && path.Clean(p)+"/" != p {
		return "", fmt.Errorf("base path %q: an absolute, clean path expected, such as /runsten/", p)
	}
	return p, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.noIdx {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	for _, prefix := range relayed {
		if strings.HasPrefix(r.URL.Path, prefix) {
			if longUpload(r) {
				// A backup of a gigabyte takes minutes to send: the server's deadlines
				// would cut it, a sender that stalls is cut off still. runsten-api
				// bounds what it reads.
				if err := httpserver.IdleReads(w, r, uploadIdle); err != nil {
					s.log.Warn("the deadlines of an upload are the server's", "err", err)
				}
				// Its response comes once the import is written, as long as it takes, as
				// runsten-api allows: no wait for the headers.
				s.proxy.ServeHTTP(w, r)
				return
			}
			s.answerWithin(w, r)
			return
		}
	}
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name != "" && name != "index.html" && fs.ValidPath(name) {
		if st, err := fs.Stat(s.files, name); err == nil && !st.IsDir() {
			if strings.HasPrefix(name, "assets/") {
				// Vite hashes the names of assets: a name never changes content.
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "no-cache")
			}
			http.ServeFileFS(w, r, s.files, name) //nolint:gosec // a valid fs.FS path cannot leave the build's root
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// An old page asking for an asset of a previous build: not the app in its place.
			http.NotFound(w, r)
			return
		}
	}
	s.serveIndex(w, r)
}

// serveIndex serves the app for any other path: the router of the front end reads it.
func (s *server) serveIndex(w http.ResponseWriter, r *http.Request) {
	var b [16]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		s.log.ErrorContext(r.Context(), "nonce", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nonce := base64.StdEncoding.EncodeToString(b[:])
	h := w.Header()
	h.Set("Content-Security-Policy", fmt.Sprintf(csp, nonce, s.imgSrc, s.conSrc))
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	var page bytes.Buffer
	page.Write(s.index[0])
	fmt.Fprintf(&page, `<meta name="csp-nonce" content="%s" />`, nonce)
	page.Write(s.meta)
	page.Write(s.index[1])
	_, _ = page.WriteTo(w)
}

// unavailable answers when runsten-api cannot be reached, 502, or did not answer within
// the wait, 504, in the error format of its JSON API for /api/.
func (s *server) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := http.StatusBadGateway, "runsten-api is unreachable"
	if errors.Is(context.Cause(r.Context()), errNoAnswer) {
		status, msg = http.StatusGatewayTimeout, errNoAnswer.Error()
	}
	s.log.WarnContext(r.Context(), msg, "path", r.URL.Path, "status", status, "error", err)
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":{"code":"unavailable","message":%q}}`+"\n", msg)
}
