//go:build !windows

package selphy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The CP1500 may return a job ID alongside an error. Only the independent
// Get-Job-Attributes reply can establish that the job belongs to this send.
func TestRecoverMissingAcknowledgement(t *testing.T) {
	const fake = `#!/bin/sh
set -eu
for script do :; done
op=$(awk '$1=="OPERATION" {print $2}' "$script")
echo "$op" >> "$LOG"
case "$op" in
Print-Job)
  case " $* " in *" -T 30 "*) ;; *) exit 2;; esac
  case " $* " in *" -L "*) ;; *) exit 2;; esac
  grep -q 'ATTR keyword print-scaling fit$' "$script"
  awk '$1=="ATTR" && $3=="job-name" && $4~/^RollMori-.+$/ {print $4}' "$script" > "$LOG.name"
  test -s "$LOG.name" && echo validated >> "$LOG"
  exit 1 ;;
Get-Jobs)
  status=client-error-not-possible
  extra="" ;;
Get-Job-Attributes)
  status=successful-ok
  name=$(cat "$LOG.name")
  extra="<key>job-name</key><string>$name$SUFFIX</string>" ;;
*) exit 2 ;;
esac
cat <<XML
<plist><dict><key>Tests</key><array><dict>
<key>Successful</key><true/><key>StatusCode</key><string>$status</string>
<key>ResponseAttributes</key><array><dict/><dict>
<key>job-id</key><integer>7</integer>$extra
</dict></array></dict></array></dict></plist>
XML
`
	for _, suffix := range []string{"", "-other"} {
		t.Run("job"+suffix, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "operations")
			if err := os.WriteFile(filepath.Join(dir, "ipptool"), []byte(fake), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":/usr/bin:/bin")
			t.Setenv("LOG", log)
			t.Setenv("SUFFIX", suffix)
			id, err := submit(t.Context(), "ipp://127.0.0.1:12345/ipp/print", paper, []byte("test"))
			data, readErr := os.ReadFile(log)
			ops := string(data)
			if readErr != nil || strings.Count(ops, "Print-Job\n") != 1 ||
				!strings.HasPrefix(ops, "Print-Job\nvalidated\n") ||
				!strings.Contains(ops, "Get-Jobs\n") || !strings.Contains(ops, "Get-Job-Attributes\n") {
				t.Fatalf("unexpected operations %q (%v)", ops, readErr)
			}
			if suffix == "" && (id != "7" || err != nil) || suffix != "" && (id != "" || err == nil) {
				t.Fatalf("unexpected job %q, error %v", id, err)
			}
		})
	}
}
