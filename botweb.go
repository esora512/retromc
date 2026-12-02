package main

// The bot page: a browser view of your bot (an isometric map around it, its bag, what it got done) and buttons to
// give it orders. Sign in with a code from /bot link in game, or with your /register password on offline accounts.
// Run with --web localhost:8080 (or BOT_WEB_ADDR) and open http://localhost:8080/bot/.

import (
	"compress/gzip"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/packethandler"
)

//go:embed web/bot
var botWebFiles embed.FS

func startBotWeb(world *level.World, addr string) {
	if addr == "" {
		return
	}
	mux := http.NewServeMux()
	registerBotWeb(mux, world)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/bot/", http.StatusFound)
	})
	go func() {
		log.Printf("Bot page on http://%s/bot/", addr)
		srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		if err := srv.ListenAndServe(); err != nil {
			log.Println("Bot page stopped:", err)
		}
	}()
}

// onWorld runs f on the game loop and waits for its answer
func onWorld[T any](world *level.World, f func() T) (T, error) {
	ch := make(chan T, 1)
	world.Enqueue(func() { ch <- f() })
	select {
	case v := <-ch:
		return v, nil
	case <-time.After(5 * time.Second):
		var zero T
		return zero, errors.New("the server is busy")
	}
}

// ---------------------------------------------------------------- rate limits

type webLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func (l *webLimiter) allow(key string, n int, per time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	keep := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < per {
			keep = append(keep, t)
		}
	}
	if len(keep) >= n {
		l.hits[key] = keep
		return false
	}
	l.hits[key] = append(keep, now)
	if len(l.hits) > 10000 { // forget everyone now and then, so the map can't grow without end
		l.hits = map[string][]time.Time{}
	}
	return true
}

var botLimits = &webLimiter{hits: map[string][]time.Time{}}

func webClientIP(r *http.Request) string {
	_, trust := os.LookupEnv("RENDER")
	if trust || os.Getenv("BOT_WEB_TRUST_PROXY") == "1" { // behind a proxy we run: it sets X-Forwarded-For
		if fwd, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ","); net.ParseIP(strings.TrimSpace(fwd)) != nil {
			return strings.TrimSpace(fwd)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// gzipWriter marks a response that reply() should compress
type gzipWriter struct {
	http.ResponseWriter
	gz *gzip.Writer
}

// ---------------------------------------------------------------- handlers

func registerBotWeb(mux *http.ServeMux, world *level.World) {
	static, _ := fs.Sub(botWebFiles, "web/bot")
	mux.Handle("/bot/", http.StripPrefix("/bot/", http.FileServer(http.FS(static))))

	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Accept-Encoding")
		if gw, ok := w.(gzipWriter); ok {
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(status)
			_ = json.NewEncoder(gw.gz).Encode(v)
			_ = gw.gz.Close()
			return
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, status int, msg string) { reply(w, status, map[string]string{"error": msg}) }

	readBody := func(w http.ResponseWriter, r *http.Request, v any) bool {
		if r.Method != http.MethodPost {
			fail(w, http.StatusMethodNotAllowed, "POST only")
			return false
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v); err != nil {
			fail(w, http.StatusBadRequest, "bad request")
			return false
		}
		return true
	}

	// signed: the handler runs with the caller's bot, on the game loop
	// each endpoint counts on its own: the page polls state every second, and that must not use up the orders' budget
	signed := func(limit int, h func(w http.ResponseWriter, r *http.Request, token string, ip string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ip := webClientIP(r)
			if !botLimits.allow("api:"+r.URL.Path+":"+ip, limit, time.Minute) {
				fail(w, http.StatusTooManyRequests, "slow down")
				return
			}
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if token == "" {
				fail(w, http.StatusUnauthorized, "sign in first")
				return
			}
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") { // the map area is ~250 KB, ~15 KB gzipped
				h(gzipWriter{w, gzip.NewWriter(w)}, r, token, ip)
				return
			}
			h(w, r, token, ip)
		}
	}

	mux.HandleFunc("/bot/api/login", func(w http.ResponseWriter, r *http.Request) {
		ip := webClientIP(r)
		var req struct{ Name, Code, Password string }
		if !readBody(w, r, &req) {
			return
		}
		if !botLimits.allow("login:"+ip, 8, time.Minute) {
			fail(w, http.StatusTooManyRequests, "too many tries, wait a minute")
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 16 {
			fail(w, http.StatusBadRequest, "type your Minecraft name")
			return
		}
		type result struct{ owner, token, hash string }
		var res result
		var err error
		if req.Code != "" {
			res, err = onWorld(world, func() result {
				owner, token := packethandler.Bots.UseLinkCode(name, req.Code)
				return result{owner: owner, token: token}
			})
		} else {
			res, err = onWorld(world, func() result { return result{owner: name, hash: world.PasswordOf(name)} })
			// the password check is slow on purpose: do it here, not on the game loop
			if err == nil && res.hash != "" && req.Password != "" && level.VerifyPassword(res.hash, req.Password) {
				res, err = onWorld(world, func() result { return result{owner: name, token: packethandler.Bots.NewSession(name)} })
			} else {
				res.token = ""
			}
		}
		if err != nil {
			fail(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if res.token == "" {
			log.Printf("Bot page: failed sign-in for %q from %s", name, ip)
			fail(w, http.StatusForbidden, "wrong code or password")
			return
		}
		log.Printf("Bot page: %s signed in from %s", res.owner, ip)
		_, _ = onWorld(world, func() bool { packethandler.Bots.Save(world); return true })
		reply(w, http.StatusOK, map[string]string{"token": res.token, "owner": res.owner})
	})

	mux.HandleFunc("/bot/api/logout", signed(30, func(w http.ResponseWriter, r *http.Request, token, ip string) {
		_, _ = onWorld(world, func() bool {
			if b := packethandler.Bots.BySession(token); b != nil {
				packethandler.Bots.Logout(b, token)
			}
			return true
		})
		reply(w, http.StatusOK, map[string]bool{"ok": true})
	}))

	mux.HandleFunc("/bot/api/state", signed(600, func(w http.ResponseWriter, r *http.Request, token, ip string) {
		// the page says where its camera is (?x=&z=), so it gets the players and bots it can see on its map
		cx, errX := strconv.ParseFloat(r.URL.Query().Get("x"), 64)
		cz, errZ := strconv.ParseFloat(r.URL.Query().Get("z"), 64)
		centred := errX == nil && errZ == nil && !math.IsNaN(cx) && !math.IsNaN(cz) && !math.IsInf(cx, 0) && !math.IsInf(cz, 0)
		v, err := onWorld(world, func() *packethandler.BotView {
			b := packethandler.Bots.BySession(token)
			if b == nil {
				return nil
			}
			b.Watched() // its owner is looking: in a fight it waits for their choice
			view := b.View(world)
			if centred {
				view = b.ViewAt(world, cx, cz)
			}
			return &view
		})
		switch {
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err.Error())
		case v == nil:
			fail(w, http.StatusUnauthorized, "sign in again")
		default:
			reply(w, http.StatusOK, v)
		}
	}))

	mux.HandleFunc("/bot/api/area", signed(240, func(w http.ResponseWriter, r *http.Request, token, ip string) {
		if !botLimits.allow("area:"+token, 5, 4*time.Second) {
			fail(w, http.StatusTooManyRequests, "slow down")
			return
		}
		// the page asks around its camera (?x=&z=); the server keeps that near the bot
		cx, errX := strconv.ParseFloat(r.URL.Query().Get("x"), 64)
		cz, errZ := strconv.ParseFloat(r.URL.Query().Get("z"), 64)
		centred := errX == nil && errZ == nil && !math.IsNaN(cx) && !math.IsNaN(cz) && !math.IsInf(cx, 0) && !math.IsInf(cz, 0)
		a, err := onWorld(world, func() *packethandler.BotArea {
			b := packethandler.Bots.BySession(token)
			if b == nil {
				return nil
			}
			area := b.Area(world, cx, cz, centred)
			return &area
		})
		switch {
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err.Error())
		case a == nil:
			fail(w, http.StatusUnauthorized, "sign in again")
		default:
			reply(w, http.StatusOK, a)
		}
	}))

	// the build plan: GET it, or POST {"blocks": [[x, y, z, id, kind], ...]} to replace it (kind may be left out)
	mux.HandleFunc("/bot/api/plan", signed(120, func(w http.ResponseWriter, r *http.Request, token, ip string) {
		var req struct{ Blocks [][]int32 }
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
				fail(w, http.StatusBadRequest, "bad request")
				return
			}
		}
		type result struct {
			plan []packethandler.PlanBlock
			ver  int64
			err  string
			auth bool
		}
		res, err := onWorld(world, func() result {
			b := packethandler.Bots.BySession(token)
			if b == nil {
				return result{auth: true}
			}
			if r.Method == http.MethodPost {
				blocks := make([]packethandler.PlanBlock, 0, len(req.Blocks))
				for _, q := range req.Blocks {
					if len(q) >= 4 && q[3] >= 0 && q[3] < 256 {
						p := packethandler.PlanBlock{X: q[0], Y: q[1], Z: q[2], Id: byte(q[3])}
						if len(q) > 4 && q[4] >= 0 && q[4] < 16 {
							p.M = byte(q[4])
						}
						blocks = append(blocks, p)
					}
				}
				if err := b.SetPlan(world, blocks); err != nil {
					return result{err: err.Error()}
				}
			}
			plan, ver := b.PlanCopy()
			return result{plan: plan, ver: ver}
		})
		switch {
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err.Error())
		case res.auth:
			fail(w, http.StatusUnauthorized, "sign in again")
		case res.err != "":
			fail(w, http.StatusBadRequest, res.err)
		default:
			out := make([][5]int32, len(res.plan))
			for i, p := range res.plan {
				out[i] = [5]int32{p.X, p.Y, p.Z, int32(p.Id), int32(p.M)}
			}
			reply(w, http.StatusOK, map[string]any{"ver": res.ver, "blocks": out})
		}
	}))

	mux.HandleFunc("/bot/api/cmd", signed(60, func(w http.ResponseWriter, r *http.Request, token, ip string) {
		var req struct {
			Cmd  string
			Args []string
		}
		if !readBody(w, r, &req) {
			return
		}
		if len(req.Args) > 8 {
			fail(w, http.StatusBadRequest, "too many arguments")
			return
		}
		type result struct {
			msg, err string
			auth     bool
		}
		res, err := onWorld(world, func() result {
			b := packethandler.Bots.BySession(token)
			if b == nil {
				return result{auth: true}
			}
			msg, err := packethandler.BotCommand(world, b, strings.ToLower(req.Cmd), req.Args, ip)
			if err != nil {
				return result{err: err.Error()}
			}
			return result{msg: msg}
		})
		switch {
		case err != nil:
			fail(w, http.StatusServiceUnavailable, err.Error())
		case res.auth:
			fail(w, http.StatusUnauthorized, "sign in again")
		case res.err != "":
			fail(w, http.StatusBadRequest, res.err)
		default:
			reply(w, http.StatusOK, map[string]string{"msg": res.msg})
		}
	}))
}
