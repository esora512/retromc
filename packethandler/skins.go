package packethandler

// Player skins for the bot page: the skin is fetched from Mojang once, then boiled down to the 3x6 pixels of the
// map's player sprite by averaging the parts of the skin each pixel stands for (hair, face, arms, shirt, legs).

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type skinEntry struct {
	colors  []string  // 18 "#rrggbb" ("" = see-through), rows of 3, then the hand; nil: no skin (yet)
	next    time.Time // when to ask Mojang again
	failed  int       // failed tries in a row
	pending bool
}

var skins = struct {
	sync.Mutex
	m   map[string]*skinEntry
	sem chan struct{}
}{m: map[string]*skinEntry{}, sem: make(chan struct{}, 2)}

const (
	skinKeep       = 12 * time.Hour // a skin (or "no custom skin") is asked for again after this
	skinFirstRetry = time.Minute    // after a failed try (timeout, Mojang busy...): 1, 2, 4... minutes
	skinMaxRetry   = 30 * time.Minute
	skinMaxKeep    = 1000
)

var skinFetch = fetchSkin // tests swap it

// SkinColors gives the sprite colours of a player's skin, or nil while it's being fetched or when there's none.
// It never waits: a missing skin is fetched in the background. A failed try keeps what was there and is tried
// again soon; only a real answer ("this is the skin", "no custom skin") is kept for long.
func SkinColors(name string) []string {
	key := strings.ToLower(name)
	skins.Lock()
	defer skins.Unlock()
	e := skins.m[key]
	if e != nil && (e.pending || time.Now().Before(e.next)) {
		return e.colors
	}
	if len(skins.m) >= skinMaxKeep {
		skins.m = map[string]*skinEntry{}
	}
	if e == nil {
		e = &skinEntry{}
		skins.m[key] = e
	}
	e.pending = true
	go func() {
		skins.sem <- struct{}{}
		colors, err := skinFetch(name)
		<-skins.sem
		skins.Lock()
		defer skins.Unlock()
		e.pending = false
		if err != nil {
			e.failed++
			wait := min(skinFirstRetry<<(e.failed-1), skinMaxRetry)
			e.next = time.Now().Add(wait)
			log.Printf("skin of %s: %v (trying again in %s)", name, err, wait)
			return
		}
		e.colors, e.failed, e.next = colors, 0, time.Now().Add(skinKeep)
	}()
	return e.colors
}

func getJSON(u string, v any) (bool, error) {
	resp, err := mojangClient.Get(u)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("%s: status %d", u, resp.StatusCode)
	}
	return true, json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(v)
}

// fetchSkin: name -> uuid -> profile -> skin png -> sprite colours. nil, nil: not a premium name.
func fetchSkin(name string) ([]string, error) {
	var id struct{ Id string }
	ok, err := getJSON("https://api.mojang.com/users/profiles/minecraft/"+url.PathEscape(name), &id)
	if err != nil { // the old address had trouble: ask the newer one
		ok, err = getJSON("https://api.minecraftservices.com/minecraft/profile/lookup/name/"+url.PathEscape(name), &id)
	}
	if !ok || err != nil {
		return nil, err
	}
	var profile struct {
		Properties []struct{ Name, Value string }
	}
	if ok, err := getJSON("https://sessionserver.mojang.com/session/minecraft/profile/"+url.PathEscape(id.Id), &profile); !ok || err != nil {
		return nil, err
	}
	var skinURL string
	for _, p := range profile.Properties {
		if p.Name != "textures" {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(p.Value)
		if err != nil {
			return nil, err
		}
		var tex struct {
			Textures struct{ SKIN struct{ URL string } }
		}
		if err := json.Unmarshal(raw, &tex); err != nil {
			return nil, err
		}
		skinURL = tex.Textures.SKIN.URL
	}
	if u, err := url.Parse(skinURL); err != nil || !strings.HasSuffix(u.Hostname(), ".minecraft.net") {
		return nil, nil // no custom skin (or not one from Mojang): keep the default look
	}
	resp, err := mojangClient.Get(skinURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	img, err := png.Decode(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return SkinSprite(img), nil
}

// SkinSprite averages a 64x32 or 64x64 skin into the 3x6 map sprite:
// hair, face, arm/shirt/arm (two rows), leg/legs/leg, leg/gap/leg; then one more: the hand (the end of the
// right arm), for the arm the page draws when the bot swings a tool
func SkinSprite(img image.Image) []string {
	b := img.Bounds()
	if b.Dx() != 64 || (b.Dy() != 32 && b.Dy() != 64) {
		return nil
	}
	tall := b.Dy() == 64
	avg := func(x0, y0, x1, y1 int) (r, g, bl, cover float64) {
		var n float64
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				cr, cg, cb, ca := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				a := float64(ca) / 0xffff
				r += float64(cr) / 257 // already premultiplied by alpha
				g += float64(cg) / 257
				bl += float64(cb) / 257
				cover += a
				n++
			}
		}
		if cover > 0 {
			r, g, bl = r/cover, g/cover, bl/cover
		}
		return r, g, bl, cover / n
	}
	hex := func(r, g, b float64) string { return fmt.Sprintf("#%02x%02x%02x", int(r), int(g), int(b)) }
	part := func(x0, y0, x1, y1 int) string {
		r, g, bl, c := avg(x0, y0, x1, y1)
		if c < 0.3 {
			return ""
		}
		return hex(r, g, bl)
	}
	// the face with the hat layer (x+32) on top where the hat covers it
	head := func(x0, y0, x1, y1 int) string {
		r, g, bl, c := avg(x0, y0, x1, y1)
		hr, hg, hb, hc := avg(x0+32, y0, x1+32, y1)
		if c == 0 {
			r, g, bl, hc = hr, hg, hb, 1
		}
		return hex(r*(1-hc)+hr*hc, g*(1-hc)+hg*hc, bl*(1-hc)+hb*hc)
	}
	// 64x64 skins have a second layer over arms, body and legs too (sleeves, jackets, hoodies: (ox, oy) further
	// on); what it covers is what you see, the same as the hat
	layer := func(x0, y0, x1, y1, ox, oy int) string {
		if !tall {
			return part(x0, y0, x1, y1)
		}
		r, g, bl, c := avg(x0, y0, x1, y1)
		hr, hg, hb, hc := avg(x0+ox, y0+oy, x1+ox, y1+oy)
		if c < 0.3 && hc < 0.3 {
			return ""
		}
		if c == 0 {
			return hex(hr, hg, hb)
		}
		return hex(r*(1-hc)+hr*hc, g*(1-hc)+hg*hc, bl*(1-hc)+hb*hc)
	}
	// the left arm and leg have their own place on 64x64 skins; on old ones they mirror the right ones
	lArmX, lArmY, lLegX, lLegY := 44, 20, 4, 20
	if tall {
		lArmX, lArmY, lLegX, lLegY = 36, 52, 20, 52
	}
	cols := [3][2]int{{8, 11}, {11, 13}, {13, 16}}
	var out []string
	for _, rows := range [][2]int{{8, 12}, {12, 16}} {
		for _, c := range cols {
			out = append(out, head(c[0], rows[0], c[1], rows[1]))
		}
	}
	for _, rows := range [][2]int{{0, 6}, {6, 12}} {
		out = append(out,
			layer(44, 20+rows[0], 48, 20+rows[1], 0, 16),
			layer(20, 20+rows[0], 28, 20+rows[1], 0, 16),
			layer(lArmX, lArmY+rows[0], lArmX+4, lArmY+rows[1], 16, 0))
	}
	out = append(out,
		layer(4, 20, 8, 26, 0, 16), layer(4, 20, 8, 24, 0, 16), layer(lLegX, lLegY, lLegX+4, lLegY+6, -16, 0),
		layer(4, 26, 8, 32, 0, 16), "", layer(lLegX, lLegY+6, lLegX+4, lLegY+12, -16, 0),
		layer(44, 29, 48, 32, 0, 16))
	return out
}

// ownerSkin: the skin a bot wears is its owner's
func ownerSkin(entityName string) []string {
	for _, b := range Bots.bots {
		if BotName(b.Owner) == entityName {
			return SkinColors(b.Owner)
		}
	}
	return nil
}
