package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// Mit RENDER_OUT=<ordner> werden die Bilder zur Sichtprüfung gespeichert.
func TestRender(t *testing.T) {
	imgs := map[string]*image.RGBA{
		"overlay.png":  renderOverlay("251 W", "Ausgang 230 W · η 92 %", 1.5, 170),
		"overlay2.png": renderOverlay("– W", "suche Netzteil …", 1.5, 170),
	}
	for _, sz := range []int{16, 20, 24, 32} {
		for _, txt := range []string{"251", "1234", "--", "87"} {
			imgs[filepath.Join("icon", txt+"_"+string(rune('0'+sz/10))+string(rune('0'+sz%10))+".png")] = renderIcon(txt, sz, color.White)
		}
	}
	for name, img := range imgs {
		opaque := 0
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				opaque++
			}
		}
		if opaque == 0 {
			t.Errorf("%s ist leer", name)
		}
		if dir := os.Getenv("RENDER_OUT"); dir != "" {
			p := filepath.Join(dir, name)
			os.MkdirAll(filepath.Dir(p), 0o755)
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, img)
			f.Close()
		}
	}
}
