package printstudio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const srgb = "/System/Library/ColorSync/Profiles/sRGB Profile.icc"
const maxProfile = 16 << 20

var errProfile = errors.New("无法使用此 RGB 打印机 ICC 配置，请检查配置文件或改用 sRGB")

type Profile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Only accept installed RGB output profiles. A content ID prevents a replaced
// file from silently changing an existing calibration. Never take a path from HTTP.
func installed(want string) ([]Profile, []byte) {
	list := []Profile{}
	if runtime.GOOS != "darwin" {
		return list, nil
	}
	dirs := []string{"/Library/ColorSync/Profiles"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Library/ColorSync/Profiles"))
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name := entry.Name()
			ext := strings.ToLower(filepath.Ext(name))
			if ext != ".icc" && ext != ".icm" {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() < 128 || info.Size() > maxProfile {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || len(b) < 128 || len(b) > maxProfile || int(binary.BigEndian.Uint32(b)) != len(b) || string(b[12:20]) != "prtrRGB " || string(b[36:40]) != "acsp" {
				continue
			}
			id := fmt.Sprintf("%x", sha256.Sum256(b))
			if id == want {
				return nil, b
			}
			if !seen[id] {
				list = append(list, Profile{id, name})
				seen[id] = true
			}
		}
	}
	return list, nil
}

func Profiles() []Profile { p, _ := installed(""); return p }

func encode(src image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 96})
	return b.Bytes(), err
}

// ColorSync applies the output transform once. The printer receives device
// RGB samples; the displayed proof converts those samples back to sRGB.
func Output(ctx context.Context, src image.Image, id string) (job, proof []byte, err error) {
	if id == "" {
		job, err = encode(src)
		return job, job, err
	}
	_, icc := installed(id)
	if icc == nil {
		return nil, nil, errProfile
	}
	return proofWithProfile(ctx, src, icc)
}

func proofWithProfile(ctx context.Context, src image.Image, icc []byte) ([]byte, []byte, error) {
	dir, err := os.MkdirTemp("", "rollmori-proof-")
	if err != nil {
		return nil, nil, errProfile
	}
	defer os.RemoveAll(dir)
	profile := filepath.Join(dir, "printer.icc")
	if os.WriteFile(profile, icc, 0600) != nil {
		return nil, nil, errProfile
	}
	var b bytes.Buffer
	if png.Encode(&b, src) != nil {
		return nil, nil, errProfile
	}
	device, err := convert(ctx, dir, b.Bytes(), "in.png", "device.png", "-e", srgb, "-M", profile, "relative")
	if err != nil {
		return nil, nil, err
	}
	job, err := encode(device)
	if err != nil {
		return nil, nil, err
	}
	// Proof the encoded job, including any JPEG quantization.
	preview, err := convert(ctx, dir, job, "job.jpg", "proof.png", "-e", profile, "-M", srgb, "relative")
	if err != nil {
		return nil, nil, err
	}
	proof, err := encode(preview)
	return job, proof, err
}

func convert(ctx context.Context, dir string, data []byte, in, out string, args ...string) (image.Image, error) {
	in = filepath.Join(dir, in)
	out = filepath.Join(dir, out)
	if os.WriteFile(in, data, 0600) != nil {
		return nil, errProfile
	}
	args = append(args, "-s", "format", "png", in, "--out", out)
	if exec.CommandContext(ctx, "/usr/bin/sips", args...).Run() != nil {
		return nil, errProfile
	}
	f, err := os.Open(out)
	if err != nil {
		return nil, errProfile
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		return nil, errProfile
	}
	return im, nil
}

// Normalize tagged sources before editing. The original JPEG already passed
// the server's size and decode checks. Ignore APP1 for ColorSync so EXIF
// orientation is applied exactly once by the shared orientation helper.
func Source(ctx context.Context, data []byte) (image.Image, error) {
	if !bytes.Contains(data, []byte("ICC_PROFILE\x00")) {
		return jpeg.Decode(bytes.NewReader(data))
	}
	if runtime.GOOS != "darwin" {
		return nil, errors.New("此平台暂不支持转换带 ICC 的原件，请先导出无配置的 sRGB JPEG")
	}
	dir, err := os.MkdirTemp("", "rollmori-source-")
	if err != nil {
		return nil, errProfile
	}
	defer os.RemoveAll(dir)
	clean := bytes.Clone(data)
	for i := 2; i+4 <= len(clean) && clean[i] == 0xff; {
		tag := clean[i+1]
		if tag == 0xda || tag == 0xd9 {
			break
		}
		if tag == 0xff {
			i++
			continue
		}
		length := int(binary.BigEndian.Uint16(clean[i+2:]))
		if length < 2 || i+2+length > len(clean) {
			return nil, errProfile
		}
		if tag == 0xe1 {
			clear(clean[i+4 : i+2+length])
		}
		i += length + 2
	}
	return convert(ctx, dir, clean, "source.jpg", "rgb.png", "-M", srgb, "relative")
}
