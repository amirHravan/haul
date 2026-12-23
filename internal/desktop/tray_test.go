package desktop

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"testing"
)

func TestPanelContrast(t *testing.T) {
	for _, size := range []int{16, 22, 24, 32, 48, 64, 128, 256, 512} {
		f, err := os.Open(fmt.Sprintf("icons/haul-%d.png", size))
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(f)
		f.Close()
		if err != nil || im.Bounds().Dx() != size || im.Bounds().Dy() != size {
			t.Fatalf("invalid %dpx icon", size)
		}
		for _, bg := range []uint32{0, 65535} {
			visible := 0
			for y := 0; y < size; y++ {
				for x := 0; x < size; x++ {
					r, g, b, a := im.At(x, y).RGBA()
					lum := (299*r+587*g+114*b)/1000 + bg*(65535-a)/65535
					if lum > bg+24000 || bg > lum+24000 {
						visible++
					}
				}
			}
			if visible < size*size/5 {
				t.Errorf("%dpx on %d: insufficient contrast", size, bg)
			}
		}
	}
}

func TestTransparentTray(t *testing.T) {
	im, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 64 || im.Bounds().Dy() != 64 {
		t.Fatal(im.Bounds())
	}
	for _, point := range [][2]int{{0, 0}, {32, 2}, {32, 18}, {32, 28}, {32, 54}, {1, 32}, {63, 32}} {
		_, _, _, a := im.At(point[0], point[1]).RGBA()
		if a != 0 {
			t.Errorf("background at %v has alpha %d", point, a)
		}
	}
	for _, point := range [][2]int{{12, 14}, {50, 14}, {32, 44}} {
		r, g, b, a := im.At(point[0], point[1]).RGBA()
		if a < 65000 || min(r, g, b) < 50000 {
			t.Errorf("missing foreground at %v", point)
		}
	}
}
