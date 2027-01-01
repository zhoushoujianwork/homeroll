package selphy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const common = `
 GROUP operation-attributes-tag
 ATTR charset attributes-charset utf-8
 ATTR language attributes-natural-language en
 ATTR uri printer-uri $uri
`

const query = `{
 OPERATION Get-Printer-Attributes` + common + `
 ATTR keyword requested-attributes printer-make-and-model,printer-uuid,document-format-supported,media-supported,media-ready,printer-state-reasons,queued-job-count,printer-state,printer-is-accepting-jobs
 STATUS successful-ok
}`

const printJob = `{
 OPERATION Print-Job` + common + `
 ATTR name requesting-user-name RollMori
 ATTR name job-name $jobname
 ATTR mimeMediaType document-format image/jpeg
 ATTR boolean ipp-attribute-fidelity true
 GROUP job-attributes-tag
 ATTR integer copies 1
 ATTR keyword media $media
 ATTR keyword print-scaling fit
 FILE $filename
 STATUS successful-ok
 EXPECT job-id OF-TYPE integer IN-GROUP job-attributes-tag
}`

type boundedOutput struct{ b bytes.Buffer }

func (out *boundedOutput) Write(p []byte) (int, error) {
	if out.b.Len()+len(p) > 256<<10 {
		return 0, errors.New("IPP response too large")
	}
	return out.b.Write(p)
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out boundedOutput
	cmd.Stdout = &out
	err := cmd.Run()
	return out.b.Bytes(), err
}

func probe(ctx context.Context, uri string) (attributes, error) {
	return request(ctx, uri, query, "", nil)
}

func submit(ctx context.Context, uri, media string, photo []byte) (string, error) {
	name := "RollMori-" + rand.Text()
	script := strings.Replace(printJob, "$jobname", name, 1)
	a, err := request(ctx, uri, script, media, photo)
	if id := a.one("job-id"); err == nil && validID(id) {
		return id, nil
	}
	// Never repeat Print-Job. Closing a timed-out connection can leave a
	// perfectly valid job processing on the printer.
	return recoverJob(ctx, uri, name)
}

func validID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 32)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}

const activeJobs = `{
 OPERATION Get-Jobs` + common + `
 ATTR keyword requested-attributes job-id
}`

const completedJobs = `{
 OPERATION Get-Jobs` + common + `
 ATTR keyword which-jobs completed
 ATTR keyword requested-attributes job-id
}`

func recoverJob(ctx context.Context, uri, name string) (string, error) {
	for _, list := range []string{activeJobs, completedJobs} {
		hint, err := request(ctx, uri, list, "", nil)
		id := hint.one("job-id")
		if err != nil || !validID(id) {
			continue
		}
		job, err := request(ctx, uri, jobQuery+id+`
 ATTR keyword requested-attributes job-id,job-name
 STATUS successful-ok
}`, "", nil)
		if err == nil && job.one("job-id") == id && job.one("job-name") == name {
			return id, nil
		}
	}
	return "", errors.New("未取得有效打印任务编号，请先核对打印机，避免重复打印")
}

func request(ctx context.Context, uri, script, media string, photo []byte) (attributes, error) {
	dir, err := os.MkdirTemp("", "rollmori-ipp-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	test := filepath.Join(dir, "job.test")
	if err := os.WriteFile(test, []byte(script), 0600); err != nil {
		return nil, err
	}
	args := []string{"-X", "-L", "-T", "3"}
	if photo != nil {
		path := filepath.Join(dir, "photo.jpg")
		if err := os.WriteFile(path, photo, 0600); err != nil {
			return nil, err
		}
		// CP1500 IPPS: a longer wait led to canceled jobs around 62 s.
		// This is the socket timeout, not a deadline for physical printing.
		args[3] = "30"
		args = append(args, "-d", "media="+media, "-f", path)
	}
	data, err := run(ctx, "ipptool", append(args, uri, test)...)
	if err != nil {
		return nil, err
	}
	return response(data, script == activeJobs || script == completedJobs)
}

type attributes map[string][]string

func (a attributes) one(k string) string {
	if len(a[k]) != 1 {
		return ""
	}
	return a[k][0]
}

// Read only the response dictionaries from ipptool -X. Request attributes
// include local paths and must not be mistaken for printer capabilities.
type node struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
	Items   []node `xml:",any"`
}

func (n node) get(key string) node {
	for i := 0; i+1 < len(n.Items); i += 2 {
		if n.Items[i].XMLName.Local == "key" && n.Items[i].Text == key {
			return n.Items[i+1]
		}
	}
	return node{}
}

func response(data []byte, jobHint bool) (attributes, error) {
	var plist node
	invalid := errors.New("无效的 IPP 响应")
	if xml.Unmarshal(data, &plist) != nil || len(plist.Items) != 1 {
		return nil, invalid
	}
	tests := plist.Items[0].get("Tests").Items
	if len(tests) != 1 || tests[0].get("Successful").XMLName.Local != "true" {
		return nil, invalid
	}
	// Some CP1500 firmware includes the last job ID in a Get-Jobs
	// error. It is only a hint for a separate successful identity check.
	code := tests[0].get("StatusCode").Text
	if code != "successful-ok" && !(jobHint && (code == "client-error-not-found" || code == "client-error-not-possible")) {
		return nil, invalid
	}
	groups := tests[0].get("ResponseAttributes").Items
	if len(groups) != 2 {
		return nil, invalid
	}
	entries := groups[1].Items
	out := attributes{}
	for i := 0; i+1 < len(entries); i += 2 {
		key, value := entries[i].Text, entries[i+1]
		items := []node{value}
		if value.XMLName.Local == "array" {
			items = value.Items
		}
		for _, v := range items {
			switch v.XMLName.Local {
			case "string", "integer":
				out[key] = append(out[key], v.Text)
			case "true", "false":
				out[key] = append(out[key], v.XMLName.Local)
			}
		}
	}
	return out, nil
}
