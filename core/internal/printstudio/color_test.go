package printstudio

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestProof(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 80, 60))
	for i := 0; i < len(im.Pix); i += 4 {
		copy(im.Pix[i:], []byte{197, 106, 57, 255})
	}
	raw, proof, e := Output(t.Context(), im, "")
	if e != nil || len(raw) == 0 || !bytes.Equal(raw, proof) {
		t.Fatal("unprofiled proof differs")
	}
	if _, _, e = Output(t.Context(), im, "/tmp/not-a-profile"); e == nil {
		t.Fatal("accepted arbitrary path")
	}
	if runtime.GOOS != "darwin" {
		return
	}
	p3 := "/System/Library/ColorSync/Profiles/Display P3.icc"
	icc, e := os.ReadFile(p3)
	if e != nil {
		t.Fatal(e)
	}
	device, proof, e := proofWithProfile(t.Context(), im, icc)
	if e != nil {
		t.Fatal(e)
	}
	pixel := func(data []byte) color.RGBA {
		img, e := jpeg.Decode(bytes.NewReader(data))
		if e != nil {
			t.Fatal(e)
		}
		return color.RGBAModel.Convert(img.At(30, 20)).(color.RGBA)
	}
	if pixel(device) == pixel(raw) || pixel(proof).R < 190 || pixel(proof).R > 204 {
		t.Fatal(pixel(raw), pixel(device), pixel(proof))
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "tagged.jpg")
	if os.WriteFile(file, device, 0600) != nil || exec.Command("/usr/bin/sips", "-e", p3, file).Run() != nil {
		t.Fatal("create tagged JPEG")
	}
	tagged, _ := os.ReadFile(file)
	img, err := Source(t.Context(), tagged)
	if err != nil {
		t.Fatal(err)
	}
	if p := color.RGBAModel.Convert(img.At(30, 20)).(color.RGBA); p.R < 190 || p.R > 204 {
		t.Fatal(p)
	}
}
