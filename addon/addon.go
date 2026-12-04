package addon

import (
	"net/http"

	"github.com/leNicDev/retromc/entities"
	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/player"
)

type Command struct {
	Name string // with the slash: "/bot"
	Help string // the line /help shows
	Mod  bool   // moderators only (those who may ban)
	Run func(w *level.World, pl *player.Player, args []string) bool
}

type Addon struct {
	Name     string
	Load     func(w *level.World)                            // once the world is loaded (on the world's goroutine)
	Tick     func(w *level.World, t *entities.EntityTracker) // every tick, after the world's own
	Save     func(w *level.World)                            // on shutdown and before a backup: write its own data now
	Stop     func(w *level.World)                            // the server is about to shut down (any goroutine; keep it short)
	Web      func(mux *http.ServeMux, w *level.World)        // add its pages to the server's web mux (any goroutine)
	Home     string                                          // its main page ("/bot/"): where "/" leads on the -web server
	Commands []Command
}

var all []*Addon

// Host and Port: where the server listens for players (set before Load)
var Host, Port string

func Register(a *Addon) { all = append(all, a) }

func All() []*Addon { return all }

func Load(w *level.World) {
	for _, a := range all {
		if a.Load != nil {
			a.Load(w)
		}
	}
}

func Tick(w *level.World, t *entities.EntityTracker) {
	for _, a := range all {
		if a.Tick != nil {
			a.Tick(w, t)
		}
	}
}

func Save(w *level.World) {
	for _, a := range all {
		if a.Save != nil {
			a.Save(w)
		}
	}
}

func Stop(w *level.World) {
	for _, a := range all {
		if a.Stop != nil {
			a.Stop(w)
		}
	}
}

func Web(mux *http.ServeMux, w *level.World) {
	for _, a := range all {
		if a.Web != nil {
			a.Web(mux, w)
		}
	}
}

func FindCommand(name string) *Command {
	for _, a := range all {
		for i := range a.Commands {
			if a.Commands[i].Name == name {
				return &a.Commands[i]
			}
		}
	}
	return nil
}
