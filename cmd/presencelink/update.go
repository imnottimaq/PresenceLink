package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var buildVersion = "0.0.0"
var buildChannel = "Stable"

const repository = "imnottimaq/PresenceLink"
const limit = 64 << 20

type asset struct{ Name, Digest string }
type release struct {
	Tag               string `json:"tag_name"`
	Body              string
	Draft, Prerelease bool
	Assets            []asset
}

func fetch(url string, max int64) ([]byte, error) {
	client := http.Client{Timeout: 90 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 4 || r.URL.Scheme != "https" {
			return errors.New("unexpected release redirect")
		}
		return nil
	}}
	resp, e := client.Get(url)
	if e != nil {
		return nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub Releases: %s", resp.Status)
	}
	return readLimited(resp.Body, max)
}
func readLimited(r io.Reader, max int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, max+1))
	if e == nil && int64(len(b)) > max {
		e = errors.New("release exceeds size limit")
	}
	return b, e
}
func versionNumber(s string) (int64, error) {
	fields := strings.Split(s, ".")
	if len(fields) != 3 {
		return 0, errors.New("invalid release version")
	}
	var n int64
	for _, v := range fields {
		x, e := strconv.ParseUint(v, 10, 16)
		if e != nil {
			return 0, e
		}
		n = n<<16 | int64(x)
	}
	return n, nil
}
func (r release) selectAsset(channel string) (asset, string, error) {
	version := strings.TrimPrefix(r.Tag, "v")
	label := version
	if r.Draft {
		return asset{}, "", errors.New("draft release")
	}
	if channel == "Nightly" {
		if r.Tag != "nightly" || !r.Prerelease {
			return asset{}, "", errors.New("unexpected nightly release")
		}
		label = "nightly"
		_, after, _ := strings.Cut(r.Body, "Nightly build ")
		version, _, _ = strings.Cut(after, " ")
	} else if r.Prerelease || r.Tag != "v"+version {
		return asset{}, "", errors.New("unexpected stable release")
	}
	n, e := versionNumber(version)
	if e != nil {
		return asset{}, "", e
	}
	current, _ := versionNumber(buildVersion)
	if channel == buildChannel && n <= current {
		return asset{}, version, nil
	}
	suffix := "windows-x64-portable.zip"
	if runtime.GOOS == "linux" {
		arch := runtime.GOARCH
		if arch == "amd64" {
			arch = "x64"
		}
		suffix = "linux-" + arch + ".tar.gz"
	}
	for _, a := range r.Assets {
		if a.Name == "PresenceLink-"+label+"-"+suffix && len(a.Digest) == 71 && strings.HasPrefix(a.Digest, "sha256:") {
			return a, version, nil
		}
	}
	return asset{}, "", errors.New("release archive or SHA-256 digest missing")
}
func unpack(data []byte, name string) ([]byte, error) {
	if strings.HasSuffix(name, ".exe") {
		z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if e != nil {
			return nil, e
		}
		for _, f := range z.File {
			if f.Name != name || !f.Mode().IsRegular() {
				continue
			}
			r, e := f.Open()
			if e != nil {
				return nil, e
			}
			defer r.Close()
			return readLimited(r, limit)
		}
	} else {
		g, e := gzip.NewReader(bytes.NewReader(data))
		if e != nil {
			return nil, e
		}
		defer g.Close()
		tr := tar.NewReader(io.LimitReader(g, limit*2))
		for {
			f, e := tr.Next()
			if e == io.EOF {
				break
			}
			if e != nil {
				return nil, e
			}
			if f.Typeflag == tar.TypeReg && path.Base(f.Name) == name {
				return readLimited(tr, limit)
			}
		}
	}
	return nil, errors.New("executable missing from release")
}
func replaceProgram(file string, data []byte) error {
	if len(data) < 1024 {
		return errors.New("truncated executable")
	}
	tmp, e := os.CreateTemp(filepath.Dir(file), ".presencelink-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(data); e == nil {
		e = tmp.Chmod(0755)
	}
	if e == nil {
		e = tmp.Sync()
	}
	if err := tmp.Close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if runtime.GOOS != "windows" {
		return os.Rename(tmp.Name(), file)
	}
	// A running Windows image can be renamed but cannot be overwritten.
	backup := file + ".previous"
	if e = os.Rename(file, backup); e != nil {
		return e
	}
	if e = os.Rename(tmp.Name(), file); e != nil {
		return errors.Join(e, os.Rename(backup, file))
	}
	return nil
}
func checkRelease(channel string, install bool) (string, error) {
	route := "latest"
	if channel == "Nightly" {
		route = "tags/nightly"
	}
	b, e := fetch("https://api.github.com/repos/"+repository+"/releases/"+route, 2<<20)
	if e != nil {
		return "", e
	}
	var r release
	if e = json.Unmarshal(b, &r); e != nil {
		return "", e
	}
	a, v, e := r.selectAsset(channel)
	if e != nil {
		return "", e
	}
	if a.Name == "" {
		return "Up to date on " + channel + ".", nil
	}
	if !install {
		return channel + " " + v + " available.", nil
	}
	data, e := fetch("https://github.com/"+repository+"/releases/download/"+r.Tag+"/"+a.Name, limit)
	if e != nil {
		return "", e
	}
	if fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != a.Digest {
		return "", errors.New("SHA-256 mismatch. Retry after publication finishes")
	}
	exe, e := unpack(data, binaryName())
	if e != nil {
		return "", e
	}
	file, e := os.Executable()
	if e != nil {
		return "", e
	}
	if e = replaceProgram(file, exe); e != nil {
		return "", e
	}
	return channel + " " + v + " installed. Restart PresenceLink to activate it.", nil
}
func (p *controls) update(install, automatic bool) {
	p.Lock()
	if p.updating || (automatic && !p.prefs.Automatic) {
		p.Unlock()
		return
	}
	p.updating = true
	channel := p.prefs.Channel
	p.result = "Checking GitHub Releases…"
	p.Unlock()
	go func() {
		msg, e := checkRelease(channel, install)
		if e != nil {
			msg = "Update failed: " + e.Error()
		}
		p.Lock()
		p.result = msg
		p.updating = false
		p.Unlock()
	}()
}
func (p *controls) autoUpdates() {
	for {
		p.update(true, true)
		time.Sleep(12 * time.Hour)
	}
}
