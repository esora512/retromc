package main

import (
	"log"
	"net/http"
	"time"

	"github.com/leNicDev/retromc/addon"
	"github.com/leNicDev/retromc/level"
)

// startAddonWeb serves the addons' pages on addr (-web or BOT_WEB_ADDR; off when empty or without addons)
func startAddonWeb(world *level.World, addr string) {
	if addr == "" || len(addon.All()) == 0 {
		return
	}
	mux := http.NewServeMux()
	addon.Web(mux, world)
	home := ""
	for _, a := range addon.All() {
		if home == "" && a.Home != "" {
			home = a.Home
		}
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" || home == "" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, home, http.StatusFound)
	})
	go func() {
		log.Printf("Addon pages on http://%s%s", addr, home)
		srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		if err := srv.ListenAndServe(); err != nil {
			log.Println("Addon pages stopped:", err)
		}
	}()
}
