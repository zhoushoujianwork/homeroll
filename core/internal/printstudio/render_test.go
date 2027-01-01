package printstudio

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

const postcard = "jpn_hagaki_100x148mm"

func TestPaperAndCentering(t *testing.T) {
	for media, want := range map[string]image.Point{postcard: {1181, 1748}, "om_dsc-photo_89x119mm": {1051, 1406}, "om_card_54x86mm": {638, 1016}} {
		portrait, e := paperRect(media, false)
		landscape, e2 := paperRect(media, true)
		if e != nil || e2 != nil || portrait.Size() != want || landscape.Size() != image.Pt(want.Y, want.X) {
			t.Fatal(media, portrait, landscape)
		}
	}
	if got := centeredFit(image.Rect(5, 10, 105, 110), image.Rect(0, 0, 200, 100)); got != image.Rect(5, 35, 105, 85) {
		t.Fatal(got)
	}
}

func TestRenderBalanceFitAndBorder(t *testing.T) {
	src := image.NewRGBA(image.Rect(10, 11, 210, 61))
	grey := color.RGBA{128, 128, 128, 255}
	draw.Draw(src, src.Bounds(), image.NewUniform(grey), image.Point{}, draw.Src)
	for _, mode := range []string{"fit", "fill"} {
		got, err := Render(t.Context(), src, "om_card_54x86mm", Design{Temperature: -8, Red: -6, Template: "plain", Fit: mode, Border: 2})
		if err != nil {
			t.Fatal(err)
		}
		if got.Bounds().Size() != image.Pt(1016, 638) || got.At(0, 100) != (color.RGBA{255, 255, 255, 255}) {
			t.Fatal("border or orientation incorrect")
		}
		if got.At(500, 300) != (color.RGBA{121, 128, 132, 255}) || src.At(100, 50) != grey {
			t.Fatal("incorrect correction or original changed", got.At(500, 300))
		}
		if (got.At(500, 45) == got.At(500, 300)) != (mode == "fill") {
			t.Fatal("fit must keep the full photo with white bars")
		}
	}
}

func TestAdjust(t *testing.T) {
	for _, tc := range []struct {
		d    Design
		want color.RGBA
	}{
		{Design{Saturation: -100}, color.RGBA{98, 98, 98, 255}},
		{Design{Brightness: 100}, color.RGBA{255, 160, 120, 255}},
		{Design{Contrast: -100}, color.RGBA{128, 128, 128, 255}},
	} {
		src := image.NewRGBA(image.Rect(0, 0, 1, 1))
		src.SetRGBA(0, 0, color.RGBA{180, 80, 40, 255})
		if e := adjust(t.Context(), src, src.Bounds(), tc.d); e != nil || src.RGBAAt(0, 0) != tc.want {
			t.Fatal(tc.d, src.RGBAAt(0, 0), e)
		}
	}
}

func TestPosterInkWithinSafeArea(t *testing.T) {
	d := Design{Template: "poster", Title: "TOUCH", Subtitle: "NES SHOWS\nHAVE A GOOD DAY", Footer: "LOOKING", Credit: "newshows", Date: "2025.07.27", Fit: "fill"}
	got, err := Render(t.Context(), image.NewGray(image.Rect(0, 0, 80, 120)), postcard, d)
	if err != nil {
		t.Fatal(err)
	}
	safe := got.Bounds().Inset(pixels(4))
	var groups [6]int
	for y := 0; y < got.Bounds().Dy(); y++ {
		for x := 0; x < got.Bounds().Dx(); x++ {
			if got.(*image.RGBA).RGBAAt(x, y).R == 0 {
				continue
			}
			if !image.Pt(x, y).In(safe) {
				t.Fatal("ink outside safe area", x, y)
			}
			if y < 350 && x < safe.Min.X+safe.Dx()/4 {
				t.Fatal("heading not aligned right")
			}
			switch {
			case y < 210:
				groups[0]++
			case y < 260:
				groups[1]++
			case y < 350:
				groups[2]++
			case y < 1400:
				t.Fatal("ink covers subject")
			case y < 1510:
				groups[3]++
			case y < 1620:
				groups[4]++
			default:
				groups[5]++
			}
		}
	}
	for i, n := range groups {
		if n == 0 {
			t.Fatal("missing text row", i)
		}
	}
	small := image.NewRGBA(image.Rect(0, 0, 1016, 638))
	if err := lettering(small, small.Bounds().Inset(pixels(10)), d); err != nil {
		t.Fatal(err)
	}
}

func TestBirthdayAndFallback(t *testing.T) {
	dst := image.NewRGBA(image.Rect(0, 0, 640, 900))
	d := Design{Template: "birthday", Title: "Happy Birthday", Date: "27 July 2025"}
	if err := lettering(dst, dst.Bounds(), d); err != nil {
		t.Fatal(err)
	}
	if cjk() != nil {
		d.Title = "一周岁快乐"
		if err := lettering(dst, dst.Bounds(), d); err != nil {
			t.Fatal(err)
		}
	}
	d.Title = "unprintable \U0010FFFF"
	if err := lettering(dst, dst.Bounds(), d); err == nil {
		t.Fatal("unsupported glyph silently accepted")
	}
}

func TestRejectInvalidDesign(t *testing.T) {
	for _, d := range []Design{
		{Template: "plain", Fit: "fill", Red: -101}, {Template: "plain", Fit: "fit", Border: 11},
		{Template: "poster", Fit: "fill", Subtitle: "a\nb\nc"}, {Template: "plain", Fit: "fill", Footer: "hidden"},
		{Template: "plain", Fit: "fit", Title: strings.Repeat("字", 41)}, {Template: "unknown", Fit: "fill"},
		{Template: "plain", Fit: "none"}, {Template: "plain", Fit: "fill", Date: "line\n"},
	} {
		if d.validate() == nil {
			t.Fatal("accepted invalid design", d)
		}
	}
	src := image.NewGray(image.Rect(0, 0, 1, 1))
	d := Design{Template: "plain", Fit: "fit"}
	if _, e := Render(t.Context(), src, "bad", d); e == nil {
		t.Fatal("unknown paper")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := Render(ctx, src, postcard, d); !errors.Is(e, context.Canceled) {
		t.Fatal("cancel ignored")
	}
}
