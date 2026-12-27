package media

import "testing"

func TestIsSequenceFrame(t *testing.T) {
	for path, want := range map[string]bool{
		"frame000": true, "/dir/Frame-123.jpg": true, `C:\tmp\FRAME_000267_take.exr`: true,
		"frame_000267.jpg": true, "frame999other": true, "frame-12.png": false,
		"frames_0001.jpg": false, "myframe123.jpg": false, "frame__123.jpg": false,
		"/frame123/keep.jpg": false, "": false,
	} {
		if got := IsSequenceFrame(path); got != want {
			t.Errorf("IsSequenceFrame(%q)=%v, want %v", path, got, want)
		}
	}
}
