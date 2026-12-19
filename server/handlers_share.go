package server

import (
	"encoding/json"
	"goUp/config"
	"goUp/types"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
)

// Read-only public share links (issue #125).
//
// A share link is /share/<token>/. It serves the same SPA, which notices the
// /share/ prefix and switches to a read-only mode (Overview, Services and
// Analytics only, no refresh or settings). Its data comes from
// /share/<token>/ws, a websocket that only answers read requests and strips
// API response bodies. The token is checked on connect and again on every
// message, so revoking a link cuts off viewers that are already connected.

// shareLinkRequest is the body of POST /api/config/share.
type shareLinkRequest struct {
	Name string `json:"name"`
}

// @Summary List, create or revoke read-only share links
// @Description GET lists links. POST {"name": "..."} creates one and returns it.
// @Description DELETE ?token=... revokes one.
// @Tags config
// @Produce json
// @Success 200 {array} config.ShareLink
// @Failure 400 {string} string "bad request"
// @Failure 500 {string} string "internal server error"
// @Router /api/config/share [get]
func (s *Server) ConfigShareApi(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch req.Method {
	case http.MethodGet:
		links := s.cfgStore.Get().ShareLinks
		if links == nil {
			links = []config.ShareLink{}
		}
		if err := json.NewEncoder(w).Encode(links); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	case http.MethodPost:
		var body shareLinkRequest
		// An empty body is fine, the link just gets a default name.
		if req.ContentLength != 0 {
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		var created config.ShareLink
		if err := s.cfgStore.Update(func(c *config.Config) error {
			link, err := config.AddShareLink(c, body.Name)
			created = link
			return err
		}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := json.NewEncoder(w).Encode(created); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	case http.MethodDelete:
		tok := req.URL.Query().Get("token")
		if tok == "" {
			http.Error(w, "missing required query parameter: token", http.StatusBadRequest)
			return
		}
		if err := s.cfgStore.Update(func(c *config.Config) error {
			return config.RemoveShareLink(c, tok)
		}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeOK(w)
	default:
		http.Error(w, "Invalid method", http.StatusBadRequest)
	}
}

// splitSharePath turns /share/<token>/<rest> into (token, rest).
func splitSharePath(p string) (token, rest string) {
	p = strings.TrimPrefix(p, "/share/")
	token, rest, _ = strings.Cut(p, "/")
	return token, rest
}

// ShareRoute serves everything under /share/<token>/: the websocket at
// .../ws and the SPA's index.html for any other path. Unknown or revoked
// tokens get a plain 404 so a guessed URL looks like nothing is there.
func (s *Server) ShareRoute(w http.ResponseWriter, req *http.Request) {
	token, rest := splitSharePath(req.URL.Path)
	if !config.ValidShareToken(s.cfgStore.Get(), token) {
		http.NotFound(w, req)
		return
	}
	// Keep the token out of Referer headers when a viewer follows a
	// service link, and keep share pages out of search engines and caches.
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Cache-Control", "no-store")

	if rest == "ws" {
		s.serveWs(w, req, token)
		return
	}
	if !s.serveUi {
		http.Error(w, "UI disabled on this server", http.StatusNotFound)
		return
	}
	index, err := fs.ReadFile(content, "static/index.html")
	if err != nil {
		http.Error(w, "UI not built", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := w.Write(index); err != nil {
		slog.Error("failed to write share page", "error", err)
	}
}

// publicHandler holds only the routes a share link needs: the share pages
// and websocket, plus the built JS/CSS they load. Serve it on its own
// address (-share-addr) and expose just that port, so the admin UI and
// config API stay off the public internet entirely.
func (s *Server) publicHandler() (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/share/", s.ShareRoute)
	if s.serveUi {
		staticFS, err := fs.Sub(content, "static")
		if err != nil {
			return nil, err
		}
		files := http.FileServer(http.FS(staticFS))
		mux.Handle("/assets/", files)
	}
	return mux, nil
}

// redactService strips fields a public viewer shouldn't see. API responses
// are fetched with the service's API key and can hold private data.
func redactService(d *types.ServiceData) {
	d.ServiceAPIResponse = ""
}

func redactServices(list []types.ServiceData) {
	for i := range list {
		redactService(&list[i])
	}
}

// redactLivePayload redacts a hub broadcast for a share link viewer.
// Messages that aren't live data (such as the "configuration updated"
// notice) pass through unchanged. Returns nil if a live payload can't be
// re-encoded, so the caller drops it rather than sending it unredacted.
func redactLivePayload(b []byte) []byte {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(b, &probe); err != nil {
		return b
	}
	if _, ok := probe["services"]; !ok {
		return b
	}
	var live types.ServiceResponse
	if err := json.Unmarshal(b, &live); err != nil {
		return nil
	}
	redactServices(live.AllServices)
	redactServices(live.DownServices)
	out, err := json.Marshal(live)
	if err != nil {
		return nil
	}
	return out
}
