package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const sessionCookie = "goim_session"

func main() {
	api, err := url.Parse(env("GOIM_WEB_API", "http://api:8080"))
	if err != nil {
		log.Fatal(err)
	}
	gateway, err := url.Parse(env("GOIM_WEB_GATEWAY", "http://gateway-1:8080"))
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: env("GOIM_WEB_ADDR", ":3000"), Handler: newWebHandler(api, gateway), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func newWebHandler(api, gateway *url.URL) http.Handler {
	apiProxy := proxy(api, false)
	wsProxy := proxy(gateway, true)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /session/login", func(w http.ResponseWriter, r *http.Request) { login(w, r, api) })
	mux.HandleFunc("GET /session", func(w http.ResponseWriter, r *http.Request) { session(w, r, api) })
	mux.HandleFunc("POST /session/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1, Secure: r.TLS != nil})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.Handle("/v1/", apiProxy)
	mux.Handle("/ws", wsProxy)
	mux.Handle("/", http.FileServer(http.Dir("cmd/web/static")))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && (r.Method != "GET" || r.URL.Path == "/ws") {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
				http.Error(w, "invalid origin", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func proxy(target *url.URL, websocket bool) http.Handler {
	p := httputil.NewSingleHostReverseProxy(target)
	director := p.Director
	p.Director = func(r *http.Request) {
		director(r)
		r.Header.Del("Authorization")
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			r.Header.Set("Authorization", "Bearer "+cookie.Value)
		}
		r.Header.Del("Cookie")
		r.Host = target.Host
		if websocket {
			r.URL.Path = "/"
			r.Header.Set("Origin", target.Scheme+"://"+target.Host)
		}
	}
	return p
}

func login(w http.ResponseWriter, r *http.Request, api *url.URL) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, api.ResolveReference(&url.URL{Path: "/v1/auth/login"}).String(), http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil {
		http.Error(w, "request failed", 500)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "服务暂不可用", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}
	var result struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(resp.Body).Decode(&result) != nil {
		http.Error(w, "invalid login response", http.StatusBadGateway)
		return
	}
	userID, err := tokenUserID(result.Token)
	if err != nil {
		http.Error(w, "invalid login response", http.StatusBadGateway)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: result.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: 86400})
	writeUser(w, userID)
}

func session(w http.ResponseWriter, r *http.Request, api *url.URL) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, api.ResolveReference(&url.URL{Path: "/v1/conversations"}).String(), nil)
	if err != nil {
		http.Error(w, "request failed", 500)
		return
	}
	req.Header.Set("Authorization", "Bearer "+cookie.Value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "服务暂不可用", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "authentication required", resp.StatusCode)
		return
	}
	userID, err := tokenUserID(cookie.Value)
	if err != nil {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	writeUser(w, userID)
}

func tokenUserID(token string) (uint64, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return 0, io.ErrUnexpectedEOF
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0, err
	}
	var claims struct {
		Subject string `json:"sub"`
	}
	if err = json.Unmarshal(data, &claims); err != nil {
		return 0, err
	}
	return strconv.ParseUint(claims.Subject, 10, 64)
}
func writeUser(w http.ResponseWriter, id uint64) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(struct {
		UserID uint64 `json:"user_id"`
	}{id})
}
