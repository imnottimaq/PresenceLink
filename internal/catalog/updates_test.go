package catalog

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUpdates(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/unchanged" {
			if r.Header.Get("If-None-Match") != "W/\"test\"" {
				t.Error("missing validator")
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", "W/\"test\"")
		if r.URL.Path == "/fail" {
			http.Error(w, "unavailable", 503)
			return
		}
		if r.URL.Path == "/bad" {
			fmt.Fprint(w, "[]")
			return
		}
		fmt.Fprint(w, "[")
		for i := 1; i <= 15000; i++ {
			if i > 1 {
				fmt.Fprint(w, ",")
			}
			fmt.Fprintf(w, `{"id":"%d","name":"Game","third_party_skus":[{"distributor":"steam","id":"%d"}],"executables":[{"os":"win32","name":"game%d.exe"}]}`, i, i, i)
		}
		fmt.Fprint(w, "]")
	}))
	defer server.Close()
	if !UpdatesEnabled(dir) || ToggleUpdates(dir) != nil {
		t.Fatal("default")
	}
	if _, e := refresh(dir, catalog, server.URL); e != nil || calls.Load() != 0 {
		t.Fatal("opt-out sent a request")
	}
	if ToggleUpdates(dir) != nil || !UpdatesEnabled(dir) {
		t.Fatal("re-enable")
	}
	data, e := refresh(dir, catalog, server.URL)
	if e != nil || !strings.Contains(data, "game1.exe") || cachedCatalog(dir) != data {
		t.Fatal(e)
	}
	if next, err := refresh(dir, data, server.URL+"/unchanged"); err != nil || next != "" {
		t.Fatal("conditional refresh", err)
	}
	if validator(dir, "different snapshot") != "" {
		t.Fatal("stale validator after cache loss")
	}
	for _, route := range []string{"/fail", "/bad"} {
		if _, e = refresh(dir, data, server.URL+route); e == nil || cachedCatalog(dir) != data {
			t.Fatal("bad update replaced cache")
		}
	}
	if e = saveCatalog(dir, catalog); e != nil || cachedCatalog(dir) != catalog {
		t.Fatal("cache replacement", e)
	}
	os.WriteFile(filepath.Join(dir, "games-v2.cache"), []byte("broken"), 0600)
	if cachedCatalog(dir) != catalog {
		t.Fatal("no fallback")
	}
}
func TestCatalogFilters(t *testing.T) {
	data, e := compileCatalog(strings.NewReader(`[{"id":"1","name":"One","executables":[{"os":"win32","name":"A.exe"},{"os":"win32","name":"B.exe","is_launcher":true},{"os":"win32","name":"C.exe","arguments":"arg"},{"os":"win32","name":"D.exe"}]},{"id":"2","name":"Two","executables":[{"os":"win32","name":"d.exe"}]}]`))
	if e != nil || data != "a.exe\t1\tOne\n" {
		t.Fatal(data, e)
	}
}
func TestSteamRules(t *testing.T) {
	data, e := compileCatalog(strings.NewReader("[{\"id\":\"99\",\"name\":\"Example\",\"third_party_skus\":[{\"distributor\":\"steam\",\"id\":\"730\"},{\"distributor\":\"steam\",\"id\":\"invalid\"},{\"distributor\":\"steam\",\"id\":\"0\"},{\"distributor\":\"xbox\",\"id\":\"42\"}]}]"))
	if e != nil || data != "steam:730\t99\tExample\n" {
		t.Fatal(e, data)
	}
}

func TestRejectPartialResponse(t *testing.T) {
	for _, bad := range []string{"[{}", "[]{}", "{}", "[{}]trailing"} {
		if _, err := compileCatalog(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}
