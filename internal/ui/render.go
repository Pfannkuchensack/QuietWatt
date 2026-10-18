package ui

import (
	"image"
	"image/color"
	"math"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	fontsOnce        sync.Once
	fontBold, fontRg *opentype.Font
	faceCache        = map[faceKey]font.Face{}
)

type faceKey struct {
	bold bool
	size float64
}

func face(bold bool, size float64) font.Face {
	fontsOnce.Do(func() {
		fontBold, _ = opentype.Parse(gobold.TTF)
		fontRg, _ = opentype.Parse(goregular.TTF)
	})
	size = math.Round(size*2) / 2
	k := faceKey{bold, size}
	if f, ok := faceCache[k]; ok {
		return f
	}
	src := fontRg
	if bold {
		src = fontBold
	}
	f, _ := opentype.NewFace(src, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	faceCache[k] = f
	return f
}

// textImage rendert s eng beschnitten in der Farbe c.
func textImage(s string, f font.Face, c color.Color) *image.RGBA {
	b, _ := font.BoundString(f, s)
	r := image.Rect(b.Min.X.Floor(), b.Min.Y.Floor(), b.Max.X.Ceil(), b.Max.Y.Ceil())
	img := image.NewRGBA(image.Rect(0, 0, max(r.Dx(), 1), max(r.Dy(), 1)))
	d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: f, Dot: fixed.P(-r.Min.X, -r.Min.Y)}
	d.DrawString(s)
	return img
}

// renderIcon zeichnet text möglichst groß in ein quadratisches Icon. Kurze
// Zahlen werden dabei vertikal gestreckt, damit sie auch bei 16 px lesbar sind.
func renderIcon(text string, sz int, c color.Color) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, sz, sz))
	src := textImage(text, face(true, 64), c)
	tw, th := float64(src.Bounds().Dx()), float64(src.Bounds().Dy())
	scale := math.Min(float64(sz)/tw, float64(sz)/th)
	w := tw * scale
	h := math.Min(float64(sz), th*scale*1.8)
	x0 := (float64(sz) - w) / 2
	y0 := (float64(sz) - h) / 2
	draw.CatmullRom.Scale(dst, image.Rect(int(math.Round(x0)), int(math.Round(y0)), int(math.Round(x0+w)), int(math.Round(y0+h))), src, src.Bounds(), draw.Over, nil)
	return dst
}

// renderOverlay zeichnet das Overlay-Panel: große Hauptzeile, kleine Infozeile.
func renderOverlay(main, sub string, scale float64, bgAlpha uint8) *image.RGBA {
	fMain := face(true, 22*scale)
	fSub := face(false, 11*scale)
	pad := int(math.Round(8 * scale))
	gap := int(math.Round(2 * scale))

	// Feste Mindestbreite, damit das Panel bei wechselnden Ziffern nicht springt.
	mw := font.MeasureString(fMain, "0000 W").Ceil()
	mainW := max(font.MeasureString(fMain, main).Ceil(), mw)
	subW := 0
	if sub != "" {
		subW = font.MeasureString(fSub, sub).Ceil()
	}
	minW := font.MeasureString(fSub, "Ausgang 000 W · η 00 %").Ceil()
	mainM, subM := fMain.Metrics(), fSub.Metrics()
	mainH := (mainM.Ascent + mainM.Descent).Ceil()
	subH := 0
	if sub != "" {
		subH = (subM.Ascent + subM.Descent).Ceil() + gap
	}
	w := max(mainW, subW, minW) + 2*pad
	h := mainH + subH + 2*pad

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRoundRect(img, img.Bounds(), 6*scale, color.NRGBA{16, 16, 18, bgAlpha})

	d := font.Drawer{Dst: img, Src: image.NewUniform(color.RGBA{255, 255, 255, 255}), Face: fMain}
	d.Dot = fixed.P((w-font.MeasureString(fMain, main).Ceil())/2, pad+mainM.Ascent.Ceil())
	d.DrawString(main)
	if sub != "" {
		d.Face = fSub
		d.Src = image.NewUniform(color.RGBA{190, 190, 195, 255})
		d.Dot = fixed.P((w-subW)/2, pad+mainH+gap+subM.Ascent.Ceil())
		d.DrawString(sub)
	}
	return img
}

// fillRoundRect füllt ein Rechteck mit kantengeglätteten runden Ecken.
func fillRoundRect(img *image.RGBA, r image.Rectangle, radius float64, c color.NRGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			cx := math.Max(float64(r.Min.X)+radius, math.Min(px, float64(r.Max.X)-radius))
			cy := math.Max(float64(r.Min.Y)+radius, math.Min(py, float64(r.Max.Y)-radius))
			cov := math.Max(0, math.Min(1, radius-math.Hypot(px-cx, py-cy)+0.5))
			if cov <= 0 {
				continue
			}
			a := float64(c.A) / 255 * cov
			img.SetRGBA(x, y, color.RGBA{uint8(float64(c.R) * a), uint8(float64(c.G) * a), uint8(float64(c.B) * a), uint8(a * 255)})
		}
	}
}

// toBGRA kopiert RGBA-Pixel (vormultipliziert) in einen BGRA-DIB-Puffer.
// Mit straight=true wird das Vormultiplizieren rückgängig gemacht (für Icons).
func toBGRA(dst []byte, img *image.RGBA, straight bool) {
	p := img.Pix
	for i := 0; i+3 < len(p) && i+3 < len(dst); i += 4 {
		r, g, b, a := p[i], p[i+1], p[i+2], p[i+3]
		if straight && a != 0 && a != 255 {
			r = uint8(min(255, int(r)*255/int(a)))
			g = uint8(min(255, int(g)*255/int(a)))
			b = uint8(min(255, int(b)*255/int(a)))
		}
		dst[i], dst[i+1], dst[i+2], dst[i+3] = b, g, r, a
	}
}
