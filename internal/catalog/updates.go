package catalog

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed games.tsv
var catalog string

type gameInfo struct{ id, name string }

const catalogURL = "https://discord.com/api/v9/applications/detectable"
const maxCatalog = 64 << 20

type appEntry struct {
	ID, Name    string
	SKUs        []struct{ Distributor, ID string } `json:"third_party_skus"`
	Executables []struct {
		Name, OS, Arguments string
		Launcher            bool `json:"is_launcher"`
	}
}

// Decode one application at a time to avoid retaining the full JSON response.
func compileCatalog(src io.Reader) (string, error) {
	limited := &io.LimitedReader{R: src, N: maxCatalog + 1}
	dec := json.NewDecoder(limited)
	token, err := dec.Token()
	if err != nil || token != json.Delim('[') {
		return "", errors.New("expected a catalog array")
	}
	rows := make(map[string]gameInfo, strings.Count(catalog, "\n"))
	add := func(key string, g gameInfo) {
		if old, ok := rows[key]; ok && old != g {
			g = gameInfo{}
		}
		rows[key] = g
	}
	for dec.More() {
		var a appEntry
		if err := dec.Decode(&a); err != nil {
			return "", err
		}
		id, e := strconv.ParseUint(a.ID, 10, 64)
		name := strings.Join(strings.Fields(a.Name), " ")
		if e != nil || id == 0 || name == "" || strings.ContainsRune(name, 0) {
			continue
		}
		for _, sku := range a.SKUs {
			if sku.Distributor != "steam" {
				continue
			}
			id, err := strconv.ParseUint(sku.ID, 10, 32)
			if err == nil && id != 0 {
				add("steam:"+strconv.FormatUint(id, 10), gameInfo{a.ID, name})
			}
		}
		for _, x := range a.Executables {
			path := strings.ToLower(strings.ReplaceAll(x.Name, "\\", "/"))
			if path == "" || x.Launcher || x.Arguments != "" || strings.HasPrefix(path, ">") || strings.ContainsAny(path, "\t\r\n\x00") {
				continue
			}
			if x.OS == "linux" {
				path = "linux:" + path
			} else if x.OS != "win32" || !strings.HasSuffix(path, ".exe") {
				continue
			}
			add(path, gameInfo{a.ID, name})
		}
	}
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return "", errors.New("unexpected trailing catalog data")
	}
	if limited.N == 0 {
		return "", errors.New("catalog too large")
	}
	lines := make([]string, 0, len(rows))
	for path, g := range rows {
		if g.id != "" {
			lines = append(lines, path+"\t"+g.id+"\t"+g.name+"\n")
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, ""), nil
}
func UpdatesEnabled(dir string) bool {
	_, e := os.Stat(filepath.Join(dir, "updates.off"))
	return os.IsNotExist(e)
}
func ToggleUpdates(dir string) error {
	p := filepath.Join(dir, "updates.off")
	if UpdatesEnabled(dir) {
		return os.WriteFile(p, nil, 0600)
	}
	return os.Remove(p)
}
func complete(data string) bool {
	return strings.Count(data, "steam:") >= 10000 && strings.Count(data, ".exe\t") >= 5000
}
func cachedCatalog(dir string) string {
	p := filepath.Join(dir, "games-v2.cache")
	info, e := os.Stat(p)
	if e != nil || info.Size() > maxCatalog {
		return catalog
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return catalog
	}
	hash, data, ok := strings.Cut(string(b), "\n")
	if !ok || hash != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) || !complete(data) {
		return catalog
	}
	return data
}
func saveCatalog(dir, data string) error {
	f, e := os.CreateTemp(dir, "catalog-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = fmt.Fprintf(f, "%x\n%s", sha256.Sum256([]byte(data)), data)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "games-v2.cache"))
}

// A validator belongs to one exact index. If the cache is lost or the
// embedded snapshot changes, the next request must fetch a complete copy.
func validator(dir, current string) string {
	b, err := os.ReadFile(filepath.Join(dir, "games.etag"))
	if err != nil {
		return ""
	}
	hash, tag, ok := strings.Cut(string(b), "\n")
	if !ok || len(tag) > 256 || strings.IndexFunc(tag, func(r rune) bool { return r < 32 || r == 127 }) >= 0 || hash != fmt.Sprintf("%x", sha256.Sum256([]byte(current))) {
		return ""
	}
	return tag
}

func refresh(dir, current, url string) (string, error) {
	if !UpdatesEnabled(dir) {
		return "", nil
	}
	client := http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequest(http.MethodGet, url, nil)
	if e != nil {
		return "", e
	}
	tag := validator(dir, current)
	if tag != "" {
		req.Header.Set("If-None-Match", tag)
	}
	r, e := client.Do(req)
	if e != nil {
		return "", e
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusNotModified && tag != "" {
		return "", nil
	}
	if r.StatusCode != http.StatusOK {
		return "", errors.New(r.Status)
	}
	data, e := compileCatalog(r.Body)
	if e != nil {
		return "", e
	}
	if !complete(data) || strings.Count(data, "\n") < max(5000, strings.Count(current, "\n")*9/10) {
		return "", errors.New("incomplete game catalog")
	}
	if !UpdatesEnabled(dir) {
		return "", nil
	}
	if data != current {
		if e = saveCatalog(dir, data); e != nil {
			return "", e
		}
	}
	if etag := r.Header.Get("ETag"); etag != "" && len(etag) <= 256 {
		value := fmt.Sprintf("%x\n%s", sha256.Sum256([]byte(data)), etag)
		if err := os.WriteFile(filepath.Join(dir, "games.etag"), []byte(value), 0600); err != nil {
			log.Print("Could not cache ETag: ", err)
		}
	}
	if data == current {
		return "", nil
	}
	return data, nil
}
func Start(dir string) (string, <-chan string) {
	data := cachedCatalog(dir)

	if !UpdatesEnabled(dir) {
		log.Print("Startup database updates disabled")
		return data, nil
	}
	ch := make(chan string, 1)
	go func() {
		next, e := refresh(dir, data, catalogURL)
		if e != nil {
			log.Printf("Database update failed, keeping local catalog: %v", e)
			return
		}
		if next == "" {
			log.Print("Game database unchanged")
			return
		}
		ch <- next
		log.Printf("Game database updated (%d rules)", strings.Count(next, "\n"))
	}()
	return data, ch
}
