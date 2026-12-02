package packethandler

import (
	"errors"
	"image"
	"image/color"
	"testing"
	"time"
)

func paint(img *image.NRGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func TestSkinSprite(t *testing.T) {
	hair := color.NRGBA{100, 50, 0, 255}
	face := color.NRGBA{200, 150, 120, 255}
	shirt := color.NRGBA{0, 160, 160, 255}
	arm := color.NRGBA{200, 150, 120, 255}
	legs := color.NRGBA{40, 40, 160, 255}
	hat := color.NRGBA{255, 0, 0, 255}

	img := image.NewNRGBA(image.Rect(0, 0, 64, 32)) // an old 64x32 skin
	paint(img, 8, 8, 16, 12, hair)
	paint(img, 8, 12, 16, 16, face)
	paint(img, 20, 20, 28, 32, shirt)
	paint(img, 44, 20, 48, 32, arm)
	paint(img, 4, 20, 8, 32, legs)

	got := SkinSprite(img)
	want := []string{"#643200", "#643200", "#643200", "#c89678", "#c89678", "#c89678",
		"#c89678", "#00a0a0", "#c89678", "#c89678", "#00a0a0", "#c89678",
		"#2828a0", "#2828a0", "#2828a0", "#2828a0", "", "#2828a0",
		"#c89678"} // and the hand
	if len(got) != len(want) {
		t.Fatalf("got %d pixels, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pixel %d: got %q, want %q", i, got[i], want[i])
		}
	}

	// a solid hat over the hair row wins; a see-through one leaves the face
	paint(img, 40, 8, 48, 12, hat)
	if got := SkinSprite(img); got[0] != "#ff0000" || got[3] != "#c89678" {
		t.Errorf("hat: got %q and %q", got[0], got[3])
	}

	// 64x64 skins have the left arm in their own place
	tall := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	paint(tall, 44, 20, 48, 32, arm)
	paint(tall, 36, 52, 40, 64, shirt)
	if got := SkinSprite(tall); got[6] != "#c89678" || got[8] != "#00a0a0" {
		t.Errorf("64x64 arms: got %q and %q", got[6], got[8])
	}

	if SkinSprite(image.NewNRGBA(image.Rect(0, 0, 32, 32))) != nil {
		t.Error("a 32x32 image isn't a skin")
	}
}

func TestSkinRetries(t *testing.T) {
	defer func(f func(string) ([]string, error)) { skinFetch = f }(skinFetch)
	steve := []string{"#111111"}
	calls, fail := 0, true
	skinFetch = func(string) ([]string, error) {
		calls++
		if fail {
			return nil, errors.New("Mojang is busy")
		}
		return steve, nil
	}
	wait := func() { // the fetch runs in the background
		for i := 0; i < 100; i++ {
			skins.Lock()
			p := skins.m["retrytest"] != nil && skins.m["retrytest"].pending
			skins.Unlock()
			if !p {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	SkinColors("RetryTest")
	wait()
	if got := SkinColors("RetryTest"); got != nil || calls != 1 {
		t.Fatalf("after a failure: %v, %d calls (it must not ask again at once)", got, calls)
	}
	skins.Lock()
	e := skins.m["retrytest"]
	if d := time.Until(e.next); d < 50*time.Second || d > 70*time.Second {
		t.Errorf("first retry in %s, want about a minute", d)
	}
	e.next = time.Now().Add(-time.Second) // a minute later...
	skins.Unlock()
	fail = false
	SkinColors("RetryTest")
	wait()
	if got := SkinColors("RetryTest"); len(got) != 1 || calls != 2 {
		t.Fatalf("after the retry: %v, %d calls", got, calls)
	}
	// a failed refresh keeps the skin it had
	skins.Lock()
	e.next = time.Now().Add(-time.Second)
	skins.Unlock()
	fail = true
	SkinColors("RetryTest")
	wait()
	if got := SkinColors("RetryTest"); len(got) != 1 {
		t.Fatalf("a failed refresh lost the skin: %v", got)
	}
	skins.Lock()
	if d := time.Until(e.next); d < 50*time.Second || d > 70*time.Second || e.failed != 1 {
		t.Errorf("after a failed refresh: retry in %s, %d failures", d, e.failed)
	}
	skins.Unlock()
}

// a 64x64 skin with a hoodie on the second layer: the sleeve covers the arm, so the arm and hand are the sleeve's
func TestSkinSpriteOverlay(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	paint(img, 44, 20, 48, 32, color.NRGBA{120, 80, 40, 255}) // a brown base arm
	paint(img, 44, 36, 48, 48, color.NRGBA{20, 20, 20, 255})  // a black sleeve over it
	paint(img, 20, 20, 28, 32, color.NRGBA{60, 90, 200, 255}) // a blue body, no jacket
	got := SkinSprite(img)
	if got[6] != "#141414" || got[18] != "#141414" {
		t.Errorf("arm %q, hand %q: want the sleeve's #141414", got[6], got[18])
	}
	if got[7] != "#3c5ac8" {
		t.Errorf("body %q: want #3c5ac8 (nothing over it)", got[7])
	}
}
