//go:build darwin

package runtime

import "testing"

func TestDarwinProbeParsers(t *testing.T) {
	if v, ok := parseDarwinLoadAvg("{ 3.58 10.02 12.49 }\n"); !ok || v != 3.58 {
		t.Fatalf("parseDarwinLoadAvg = (%v, %v), want (3.58, true)", v, ok)
	}
	if _, ok := parseDarwinLoadAvg(""); ok {
		t.Fatal("expected empty loadavg to fail")
	}

	onBatt, pct := parseDarwinPmsetBatt("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=123)\t42%; discharging; 3:10 remaining\n")
	if !onBatt || pct != 42 {
		t.Fatalf("battery parse = (%v, %d), want (true, 42)", onBatt, pct)
	}
	onBatt, pct = parseDarwinPmsetBatt("Now drawing from 'AC Power'\n")
	if onBatt || pct != -1 {
		t.Fatalf("AC parse = (%v, %d), want (false, -1)", onBatt, pct)
	}

	if !parseDarwinLowPower(" lowpowermode         1\n") {
		t.Fatal("expected lowpowermode 1 to be true")
	}
	if parseDarwinLowPower(" lowpowermode         0\n") {
		t.Fatal("expected lowpowermode 0 to be false")
	}

	cases := []struct {
		name  string
		raw   string
		mount string
		want  StorageKind
	}{
		{
			name:  "internal_ssd",
			raw:   "   Protocol: Apple Fabric\n   Device Location: Internal\n   Solid State: Yes\n",
			mount: "/",
			want:  StorageSSD,
		},
		{
			name:  "usb_nvme_info_not_available",
			raw:   "   Protocol: USB\n   Device Location: External\n   Solid State: Info not available\n",
			mount: "/Volumes/FastNVMe",
			want:  StorageExternal,
		},
		{
			name:  "usb_hdd",
			raw:   "   Protocol: USB\n   Device Location: External\n   Solid State: No\n",
			mount: "/Volumes/BackupHDD",
			want:  StorageHDD,
		},
		{
			name:  "smb_share",
			raw:   "   Protocol: SMB\n   File System Personality: smbfs\n",
			mount: "/Volumes/NAS",
			want:  StorageNetwork,
		},
	}
	for _, tc := range cases {
		if got := parseDarwinDiskutilInfo(tc.raw, tc.mount); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
