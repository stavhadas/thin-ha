// Spike S-7: the page published through Tailscale Funnel (docs/spikes/S-7.md).
// It listens on loopback only and knows nothing about the hub. It logs no
// client addresses and no cookie values.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

//go:embed page.html
var page []byte

const (
	cookie = "s7_login"
	forged = "192.0.2.77" // the address s7.sh puts in its forged X-Forwarded-For
)

func icon(size int) http.HandlerFunc {
	m := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(m, m.Bounds(), image.NewUniform(color.RGBA{37, 99, 235, 255}), image.Point{}, draw.Src)
	draw.Draw(m, image.Rect(size/4, size/4, size*3/4, size*3/4), image.NewUniform(color.White), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		log.Fatal(err)
	}
	return static("image/png", b.Bytes())
}

func static(kind string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write(body)
	}
}

// platform is all that is logged about a client.
func platform(ua string) string {
	for _, p := range []string{"Android", "iPhone", "iPad", "Windows", "Macintosh", "curl"} {
		if strings.Contains(ua, p) {
			return p
		}
	}
	return "other"
}

func hasCookie(r *http.Request) bool {
	c, err := r.Cookie(cookie)
	return err == nil && c.Value == "yes"
}

// headers reports what the proxy did, without the client's address.
func headers(w http.ResponseWriter, r *http.Request) {
	names := []string{}
	for k := range r.Header {
		names = append(names, k)
	}
	xff := r.Header.Values("X-Forwarded-For")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"host": r.Host, "header_names": names, "proto": r.Header.Get("X-Forwarded-Proto"),
		"xff_values": len(xff), "xff_entries": len(strings.Split(strings.Join(xff, ","), ",")),
		"xff_has_forged": strings.Contains(strings.Join(xff, ","), forged),
		"funnel":         r.Header.Get("Tailscale-Funnel-Request"),
		"user_header":    r.Header.Get("Tailscale-User-Login") != "",
		"user_is_forged": r.Header.Get("Tailscale-User-Login") == "forged@example.com",
	})
}

func ws(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	start, who := time.Now(), platform(r.UserAgent())
	var hello struct {
		Standalone bool `json:"standalone"`
	}
	hctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	err = wsjson.Read(hctx, c, &hello)
	cancel()
	if err != nil {
		return
	}
	funnel := r.Header.Get("Tailscale-Funnel-Request") != ""
	log.Printf("ws_open client=%s standalone=%t cookie=%t funnel=%t", who, hello.Standalone, hasCookie(r), funnel)
	ctx := c.CloseRead(r.Context())
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		sec := int(time.Since(start).Seconds())
		// Ping needs a pong back, so this also proves the phone still answers.
		wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := wsjson.Write(wctx, c, map[string]int{"seconds": sec})
		if err == nil {
			err = c.Ping(wctx)
		}
		cancel()
		if err != nil {
			log.Printf("ws_close client=%s funnel=%t seconds=%d", who, funnel, sec)
			return
		}
		if sec >= 600 && sec < 605 {
			log.Printf("ws_10min client=%s funnel=%t", who, funnel)
		}
		<-t.C
	}
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8443", "loopback address")
	flag.Parse()
	log.SetOutput(os.Stdout)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		state := "no"
		if hasCookie(r) {
			state = "yes"
		}
		_, _ = w.Write(bytes.ReplaceAll(page, []byte("{{COOKIE}}"), []byte(state)))
	})
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: cookie, Value: "yes", Path: "/", MaxAge: 86400, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /headers", headers)
	mux.HandleFunc("GET /ws", ws)
	mux.HandleFunc("GET /icon-192.png", icon(192))
	mux.HandleFunc("GET /icon-512.png", icon(512))
	mux.HandleFunc("GET /sw.js", static("text/javascript", []byte(`self.addEventListener('fetch', () => {});`)))
	mux.HandleFunc("GET /app.webmanifest", static("application/manifest+json", []byte(`{"name":"S-7 trial","short_name":"S-7","start_url":"/","display":"standalone","background_color":"#ffffff","theme_color":"#2563eb","icons":[{"src":"/icon-192.png","sizes":"192x192","type":"image/png"},{"src":"/icon-512.png","sizes":"512x512","type":"image/png"}]}`)))
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("listening on %s", *addr)
	log.Fatal(srv.ListenAndServe())
}
