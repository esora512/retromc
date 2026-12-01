package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/leNicDev/retromc/level"
	"github.com/leNicDev/retromc/player"
)

type livePlayer struct {
	Name  string  `json:"name"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Z     float64 `json:"z"`
	World string  `json:"world"`
}

func startLivemap(world *level.World) {
	if dir := os.Getenv("LIVEMAP_DIR"); dir != "" {
		go func() {
			for range time.Tick(2 * time.Second) {
				ch := make(chan []livePlayer, 1)
				world.Enqueue(func() {
					ps := []livePlayer{}
					world.ForEachPlayer(func(pl *player.Player) {
						name := map[int32]string{0: "overworld", -1: "nether", level.SkyDim: "sky"}[pl.Dimension]
						if name == "" || pl.IsBot {
							return
						}
						ps = append(ps, livePlayer{pl.Username, pl.X, pl.Y, pl.Z, name})
					})
					ch <- ps
				})
				data, _ := json.Marshal(map[string]any{"time": time.Now().Unix(), "players": <-ch})
				// write then rename, so the page never reads half a file
				tmp := filepath.Join(dir, ".players.json.tmp")
				err := os.WriteFile(tmp, data, 0o644)
				if err == nil {
					err = os.Rename(tmp, filepath.Join(dir, "players.json"))
				}
				if err != nil {
					log.Println("livemap:", err)
				}
			}
		}()
	}
	if mins, _ := strconv.Atoi(os.Getenv("MAP_SAVE_MINUTES")); mins > 0 {
		go func() {
			for range time.Tick(time.Duration(mins) * time.Minute) {
				world.Enqueue(func() { level.SaveMcRegion(world, world.WorldDir) }) // only chunks that changed
			}
		}()
	}
}
