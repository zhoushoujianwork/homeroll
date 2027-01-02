package printstudio

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var bold = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobold.TTF) })
var italic = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobolditalic.TTF) })

// Fonts stay on the user's machine. Load a system CJK collection only when
// a character isn't available in the bundled Latin face.
var cjk = sync.OnceValue(func() *opentype.Font {
	for _, path := range []string{
		"/System/Library/Fonts/Hiragino Sans GB.ttc",
		"/System/Library/Fonts/STHeiti Medium.ttc",
		`C:\Windows\Fonts\msyhbd.ttc`,
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		col, err := opentype.ParseCollection(data)
		if err != nil {
			continue
		}
		if f, err := col.Font(0); err == nil {
			return f
		}
	}
	return nil
})

// Rasterize using the actual ink bounds including overhangs. Reject missing
// characters so that a customer's words never turn into blank squares.
func textMask(s string, f *opentype.Font, size int, tracking float64, maxWidth, maxHeight int) (*image.Alpha, error) {
	for size >= 8 {
		opts := &opentype.FaceOptions{Size: float64(size), DPI: 72}
		latin, err := opentype.NewFace(f, opts)
		if err != nil {
			return nil, err
		}
		var fallback font.Face
		type glyph struct {
			face font.Face
			pos  fixed.Point26_6
			r    rune
		}
		var glyphs []glyph
		var pen fixed.Point26_6
		var ink image.Rectangle
		for _, r := range s {
			face := latin
			if _, ok := face.GlyphAdvance(r); !ok {
				if fallback == nil && cjk() != nil {
					fallback, err = opentype.NewFace(cjk(), opts)
					if err != nil {
						return nil, err
					}
				}
				face = fallback
			}
			if face == nil {
				return nil, fmt.Errorf("本机缺少字符 %q 的打印字体", r)
			}
			bounds, _, _, advance, ok := face.Glyph(pen, r)
			if !ok || bounds.Empty() && !unicode.IsSpace(r) {
				return nil, fmt.Errorf("无法打印字符 %q，请更换文字", r)
			}
			glyphs = append(glyphs, glyph{face, pen, r})
			ink = ink.Union(bounds)
			pen.X += advance + fixed.Int26_6(float64(size)*tracking*64)
		}
		if ink.Empty() {
			return nil, errors.New("打印文字为空")
		}
		if ink.Dx() > maxWidth || ink.Dy() > maxHeight {
			size = min(size-1, size*maxWidth/ink.Dx(), size*maxHeight/ink.Dy())
			continue
		}
		mask := image.NewAlpha(image.Rectangle{Max: ink.Size()})
		for _, g := range glyphs {
			bounds, m, p, _, _ := g.face.Glyph(g.pos, g.r)
			draw.DrawMask(mask, bounds.Sub(ink.Min), image.White, image.Point{}, m, p, draw.Over)
		}
		return mask, nil
	}
	return nil, errors.New("文字无法放入相纸安全区，请缩短文字或减小边框")
}

func lettering(dst *image.RGBA, frame image.Rectangle, d Design) error {
	return letteringAtDPI(dst, frame, defaultDPI, d)
}

func letteringAtDPI(dst *image.RGBA, frame image.Rectangle, dpi int, d Design) error {
	if d.Title+d.Subtitle+d.Date+d.Footer+d.Credit == "" {
		return nil
	}
	face, err := bold()
	if err != nil {
		return err
	}
	titleFace := face
	birthday := d.Template == "birthday"
	if birthday {
		titleFace, err = italic()
		if err != nil {
			return err
		}
	}
	// Place all lettering inside the paper before handing it to the printer.
	// Positions are relative to the inset frame for every supported orientation.
	safe := frame.Inset(pixelsFor(4, dpi) + 2)
	if safe.Empty() {
		return errors.New("文字无法放入相纸安全区，请缩短文字或减小边框")
	}
	w, h := safe.Dx(), safe.Dy()
	line := func(s string, f *opentype.Font, centerY, height, width, spacing float64, right bool) error {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		boxH := max(9, int(height*float64(h)))
		mask, err := textMask(s, f, boxH*3/2, spacing, int(width*float64(w)), boxH)
		if err != nil {
			return err
		}
		x := (w - mask.Bounds().Dx()) / 2
		if right {
			x = w - mask.Bounds().Dx()
		}
		y := int(centerY*float64(h)) - mask.Bounds().Dy()/2
		rect := mask.Bounds().Add(safe.Min).Add(image.Pt(x, y))
		if !rect.In(safe) {
			return errors.New("打印文字超出安全区")
		}
		// A fine contrasting keyline keeps white text visible over light photos.
		offset := max(1, min(w, h)/500)
		shadow := color.NRGBA{12, 18, 30, 96}
		ink := color.NRGBA{255, 255, 255, 255}
		if birthday {
			shadow = color.NRGBA{128, 40, 24, 175}
			ink = color.NRGBA{255, 244, 208, 255}
		}
		for _, pt := range []image.Point{{0, offset}, {offset, 0}, {0, -offset}, {-offset, 0}} {
			draw.DrawMask(dst, rect.Add(pt), image.NewUniform(shadow), image.Point{}, mask, image.Point{}, draw.Over)
		}
		draw.DrawMask(dst, rect, image.NewUniform(ink), image.Point{}, mask, image.Point{}, draw.Over)
		return nil
	}
	if d.Template == "poster" {
		if err := line(d.Title, face, .048, .075, .64, .065, true); err != nil {
			return err
		}
		for i, row := range strings.Split(d.Subtitle, "\n") {
			if err := line(row, face, .116+float64(i)*.029, .018, .6, .045, true); err != nil {
				return err
			}
		}
		if err := line(d.Footer, face, .925, .04, .88, .075, false); err != nil {
			return err
		}
		if err := line(d.Credit, face, .975, .014, .8, .45, false); err != nil {
			return err
		}
		return line(d.Date, face, .85, .023, .8, .1, false)
	}
	if err := line(d.Title, titleFace, .065, .09, .94, .03, false); err != nil {
		return err
	}
	return line(d.Date, face, .95, .032, .88, .12, false)
}
