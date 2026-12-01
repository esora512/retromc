package packethandler

import (
	"image"
	"image/color"
	"testing"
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
		"#2828a0", "#2828a0", "#2828a0", "#2828a0", "", "#2828a0"}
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
