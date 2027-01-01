// Package printstudio composes an opaque, paper-sized print without changing the original.
package printstudio

import (
	"context"
	"errors"
	"image"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/image/draw"
)

type Design struct {
	Temperature int    `json:"temperature"`
	Red         int    `json:"red"`
	Brightness  int    `json:"brightness"`
	Contrast    int    `json:"contrast"`
	Saturation  int    `json:"saturation"`
	Profile     string `json:"profile"`
	Fit         string `json:"fit"`
	Template    string `json:"template"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Footer      string `json:"footer"`
	Credit      string `json:"credit"`
	Date        string `json:"date"`
	Border      int    `json:"border"`
}

func (d Design) validate() error {
	for _, v := range []int{d.Temperature, d.Red, d.Brightness, d.Contrast, d.Saturation} {
		if v < -100 || v > 100 {
			return errors.New("调色数值必须在 -100 到 100 之间")
		}
	}
	if d.Border < 0 || d.Border > 10 || (d.Fit != "fit" && d.Fit != "fill") || (d.Template != "plain" && d.Template != "birthday" && d.Template != "poster") {
		return errors.New("不支持的照片排版或边框")
	}
	if d.Template != "poster" && (d.Subtitle != "" || d.Footer != "" || d.Credit != "") {
		return errors.New("请切换到海报模板再填写副标题和页脚")
	}
	for _, field := range []struct {
		s         string
		length    int
		multiline bool
	}{
		{d.Title, 40, false}, {d.Subtitle, 60, true}, {d.Footer, 40, false}, {d.Credit, 30, false}, {d.Date, 20, false},
	} {
		if !utf8.ValidString(field.s) || utf8.RuneCountInString(field.s) > field.length || strings.Count(field.s, "\n") > 1 {
			return errors.New("打印文字过长或换行过多")
		}
		for _, r := range field.s {
			if unicode.IsControl(r) && !(field.multiline && r == '\n') {
				return errors.New("打印文字含有不支持的控制字符")
			}
		}
	}
	return nil
}

// CP1500 prints at 300 dpi. Round just once when converting units.
func pixels(mm int) int { return (mm*3000 + 127) / 254 }

func paperRect(media string, landscape bool) (image.Rectangle, error) {
	var w, h int
	switch media {
	case "jpn_hagaki_100x148mm":
		w, h = 100, 148
	case "om_dsc-photo_89x119mm":
		w, h = 89, 119
	case "om_card_54x86mm":
		w, h = 54, 86
	default:
		return image.Rectangle{}, errors.New("暂不支持在该尺寸的相纸上排版")
	}
	if landscape {
		w, h = h, w
	}
	return image.Rect(0, 0, pixels(w), pixels(h)), nil
}

// centeredFit returns the largest centered rectangle with aspect's proportions.
func centeredFit(box, aspect image.Rectangle) image.Rectangle {
	scale := min(float64(box.Dx())/float64(aspect.Dx()), float64(box.Dy())/float64(aspect.Dy()))
	w := max(1, int(math.Round(float64(aspect.Dx())*scale)))
	h := max(1, int(math.Round(float64(aspect.Dy())*scale)))
	return image.Rect(0, 0, w, h).Add(box.Min.Add(image.Pt((box.Dx()-w)/2, (box.Dy()-h)/2)))
}

// Render expects upright sRGB pixels. Profile conversion is a separate output
// step, applied to the finished composition including the lettering.
func Render(ctx context.Context, src image.Image, media string, d Design) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := d.validate(); err != nil {
		return nil, err
	}
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("缺少照片")
	}
	from := src.Bounds()
	sheet, err := paperRect(media, from.Dx() > from.Dy())
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(sheet)
	draw.Draw(out, sheet, image.White, image.Point{}, draw.Src)
	frame := sheet.Inset(pixels(d.Border))
	to := frame
	if d.Fit == "fill" {
		from = centeredFit(from, to)
	} else {
		to = centeredFit(to, from)
	}
	// Bound the kernel scaler's intermediate buffer on very large originals.
	if int64(from.Dy())*int64(to.Dx()) > 4_000_000 {
		mid := image.NewRGBA(image.Rect(0, 0, to.Dx()*2, to.Dy()*2))
		draw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, from, draw.Src, nil)
		src, from = mid, mid.Bounds()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	draw.CatmullRom.Scale(out, to, src, from, draw.Over, nil)
	if err := adjust(ctx, out, to, d); err != nil {
		return nil, err
	}
	if err := lettering(out, frame, d); err != nil {
		return nil, err
	}
	return out, ctx.Err()
}

func channel(n float64) uint8 { return uint8(min(255, max(0, n+0.5))) }

// Balance midtones more strongly than highlights or shadows. Keep the paper,
// border and lettering out of the photo adjustment pass.
func adjust(ctx context.Context, img *image.RGBA, area image.Rectangle, d Design) error {
	if d.Temperature == 0 && d.Red == 0 && d.Brightness == 0 && d.Contrast == 0 && d.Saturation == 0 {
		return ctx.Err()
	}
	bright := float64(d.Brightness) * 0.8
	contrast := 1 + float64(d.Contrast)/100
	sat := 1 + float64(d.Saturation)/100
	warm := float64(d.Temperature) * 0.45
	red := float64(d.Red) * 0.55
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := img.Pix[img.PixOffset(area.Min.X, y):img.PixOffset(area.Max.X, y)]
		for i := 0; i < len(row); i += 4 {
			r, g, b := float64(row[i]), float64(row[i+1]), float64(row[i+2])
			luma := 0.2126*r + 0.7152*g + 0.0722*b
			weight := 4 * luma * (255 - luma) / (255 * 255)
			mid := (luma-127.5)*contrast + 127.5 + bright
			row[i] = channel(mid + (r-luma)*sat*contrast + weight*(warm+red))
			row[i+1] = channel(mid + (g-luma)*sat*contrast)
			row[i+2] = channel(mid + (b-luma)*sat*contrast - weight*warm)
		}
	}
	return nil
}
