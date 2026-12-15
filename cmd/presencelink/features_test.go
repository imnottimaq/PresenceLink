package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"net"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApprovalRequired(t *testing.T) {
	seed := []byte("0123456789abcdef")
	cfg := serverTLS(seed)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go serve(tls.Server(c, cfg), "")
		}
	}()
	addr := l.Addr().String()
	if _, e = pairWith(addr, func(string) {}); e == nil {
		t.Fatal("unarmed host accepted pairing")
	}
	for _, allow := range []bool{false, true} {
		if e = pairing.arm(); e != nil {
			t.Fatal(e)
		}
		code, e := pairWith(addr, func(id string) {
			deadline := time.Now().Add(2 * time.Second)
			for {
				pairing.Lock()
				pending := pairing.pending
				pairing.Unlock()
				if pending != nil {
					if pending.fingerprint != id {
						t.Error("TLS fingerprints differ")
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("request missing")
				}
				time.Sleep(time.Millisecond)
			}
			if pairing.decide("stale", true) == nil {
				t.Fatal("stale decision accepted")
			}
			if err := pairing.decide(id, allow); err != nil {
				t.Fatal(err)
			}
		})
		if allow && (e != nil || code != enc.EncodeToString(seed)) {
			t.Fatal("approval failed", e)
		}
		if !allow && (e == nil || code != "") {
			t.Fatal("secret released without approval")
		}
		if pairing.open() {
			t.Fatal("approval window left open")
		}
	}
	client := config(seed, false)
	if c, e := tls.Dial("tcp4", addr, client); e != nil {
		t.Fatal(e)
	} else {
		c.Close()
	}
}

func TestControls(t *testing.T) {
	dir := t.TempDir()
	p := &controls{url: "http://127.0.0.1:1234/random", file: filepath.Join(dir, "prefs"), dir: dir, h: &hosts{}}
	form := url.Values{"do": {"save"}, "channel": {"Nightly"}, "automatic": {"on"}}
	for _, origin := range []string{"https://elsewhere.invalid", "http://127.0.0.1:1234"} {
		r := httptest.NewRequest("POST", p.url, strings.NewReader(form.Encode()))
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if strings.HasPrefix(origin, "https") && (w.Code != 403 || p.prefs.Automatic) {
			t.Fatal("foreign origin accepted")
		}
	}
	if p.prefs.Channel != "Nightly" || !p.prefs.Automatic {
		t.Fatal("preferences not saved")
	}
	if _, e := os.Stat(p.file); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest("GET", p.url, nil))
	if !strings.Contains(w.Body.String(), "</html>") || !strings.Contains(w.Body.String(), "Nightly") {
		t.Fatal("settings did not render")
	}
}
func TestUpdateArchives(t *testing.T) {
	data := bytes.Repeat([]byte{7}, 2048)
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create("DiscordPC.exe")
	f.Write(data)
	z.Close()
	if _, e := unpack(b.Bytes(), "GamingPC.exe"); e == nil {
		t.Fatal("selected wrong role")
	}
	if out, e := unpack(b.Bytes(), "DiscordPC.exe"); e != nil || !bytes.Equal(out, data) {
		t.Fatal(e)
	}
	b.Reset()
	gz := gzip.NewWriter(&b)
	tr := tar.NewWriter(gz)
	tr.WriteHeader(&tar.Header{Name: "archive/presencelink", Mode: 0755, Size: int64(len(data))})
	tr.Write(data)
	tr.Close()
	gz.Close()
	if out, e := unpack(b.Bytes(), "presencelink"); e != nil || !bytes.Equal(out, data) {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "test")
	os.WriteFile(file, []byte("old"), 0700)
	if e := replaceProgram(file, data); e != nil {
		t.Fatal(e)
	}
	if result, _ := os.ReadFile(file); !bytes.Equal(result, data) {
		t.Fatal("not replaced")
	}
}
func TestReleaseChoice(t *testing.T) {
	names := []string{"windows-x64-portable.zip", "linux-x64.tar.gz", "linux-arm64.tar.gz"}
	for _, channel := range []string{"Stable", "Nightly"} {
		r := release{Tag: "v4.12.3"}
		label := "4.12.3"
		if channel == "Nightly" {
			r = release{Tag: "nightly", Prerelease: true, Body: "Nightly build 4.12.3 - test"}
			label = "nightly"
		}
		for _, n := range names {
			r.Assets = append(r.Assets, asset{"PresenceLink-" + label + "-" + n, "sha256:" + strings.Repeat("a", 64)})
		}
		if a, v, e := r.selectAsset(channel); e != nil || a.Name == "" || v != "4.12.3" {
			t.Fatal(a, v, e)
		}
	}
}
