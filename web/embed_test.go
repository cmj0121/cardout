package web

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"testing/fstest"
)

// diskFiles lists the regular files under web/static that //go:embed takes (it
// leaves out names starting with "." or "_"), split into the ones the binary
// serves and the JS unit tests living beside them.
func diskFiles(t *testing.T) (served, tests []string) {
	t.Helper()
	err := fs.WalkDir(os.DirFS("static"), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if base := path.Base(name); name != "." && (base[0] == '.' || base[0] == '_') {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(name, ".test.js") {
			tests = append(tests, name)
		} else {
			served = append(served, name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk static: %v", err)
	}
	if len(served) == 0 || len(tests) == 0 {
		t.Fatalf("static holds %d served and %d test files, want both", len(served), len(tests))
	}
	return served, tests
}

func TestAssetsHidesTestFiles(t *testing.T) {
	assets := Assets()
	_, tests := diskFiles(t)
	for _, name := range tests {
		if f, err := assets.Open(name); !errors.Is(err, fs.ErrNotExist) {
			if err == nil {
				_ = f.Close()
			}
			t.Errorf("Open(%q) = %v, want fs.ErrNotExist", name, err)
		}
		if _, err := fs.Stat(assets, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(%q) = %v, want fs.ErrNotExist", name, err)
		}
		if _, err := fs.ReadFile(assets, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("ReadFile(%q) = %v, want fs.ErrNotExist", name, err)
		}
		entries, err := fs.ReadDir(assets, path.Dir(name))
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", path.Dir(name), err)
		}
		for _, e := range entries {
			if e.Name() == path.Base(name) {
				t.Errorf("ReadDir(%q) lists %q", path.Dir(name), e.Name())
			}
		}
		if m, _ := fs.Glob(assets, name); len(m) != 0 {
			t.Errorf("Glob(%q) = %v, want none", name, m)
		}
	}
}

func TestAssetsKeepsEveryOtherFile(t *testing.T) {
	assets := Assets()
	served, _ := diskFiles(t)
	var got []string
	err := fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		got = append(got, name)
		return nil
	})
	if err != nil {
		t.Fatalf("walk assets: %v", err)
	}
	if strings.Join(got, "\n") != strings.Join(served, "\n") {
		t.Errorf("Assets() files = %v, want %v", got, served)
	}
	for _, name := range served {
		want, err := os.ReadFile("static/" + name)
		if err != nil {
			t.Fatalf("read %q from disk: %v", name, err)
		}
		if b, err := fs.ReadFile(assets, name); err != nil || string(b) != string(want) {
			t.Errorf("ReadFile(%q) = %d bytes, %v; want %d bytes", name, len(b), err, len(want))
		}
	}
}

func TestAssetsDirReadInBatchesSkipsTestFiles(t *testing.T) {
	f, err := Assets().Open("js")
	if err != nil {
		t.Fatalf("Open(js): %v", err)
	}
	defer func() { _ = f.Close() }()
	dir, ok := f.(fs.ReadDirFile)
	if !ok {
		t.Fatalf("Open(js) = %T, want an fs.ReadDirFile", f)
	}
	want, err := fs.ReadDir(Assets(), "js")
	if err != nil {
		t.Fatalf("ReadDir(js): %v", err)
	}
	var got int
	for {
		entries, err := dir.ReadDir(1)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("ReadDir(1): %v", err)
		}
		if len(entries) != 1 || strings.HasSuffix(entries[0].Name(), ".test.js") {
			t.Fatalf("ReadDir(1) = %v, want one served entry", entries)
		}
		got++
	}
	if got != len(want) {
		t.Errorf("batched ReadDir saw %d entries, want %d", got, len(want))
	}
}

func TestAssetsOverHTTPServesNoTestFile(t *testing.T) {
	h := http.FileServerFS(Assets())
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}
	served, tests := diskFiles(t)
	dirs := map[string]bool{}
	for _, name := range tests {
		dirs[path.Dir(name)] = true
		if rec := get("/" + name); rec.Code != http.StatusNotFound {
			t.Errorf("GET /%s = %d, want 404", name, rec.Code)
		}
	}
	for dir := range dirs {
		rec := get("/" + dir + "/")
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), ".test.js") {
			t.Errorf("GET /%s/ = %d, listing test files: %v", dir, rec.Code, strings.Contains(rec.Body.String(), ".test.js"))
		}
	}
	for _, name := range served {
		if name == "index.html" {
			continue // FileServer redirects it to "/"
		}
		if rec := get("/" + name); rec.Code != http.StatusOK {
			t.Errorf("GET /%s = %d, want 200", name, rec.Code)
		}
	}
}

func TestAssetsContainsStaticFiles(t *testing.T) {
	assets := Assets()
	for _, name := range []string{"index.html", "app.js", "style.css", "logo.svg", "vendor/marked/marked.esm.js", "vendor/marked/LICENSE", "js/i18n.js", "js/locales/en.js", "js/locales/zh-TW.js"} {
		if _, err := fs.Stat(assets, name); err != nil {
			t.Errorf("Assets() missing %q: %v", name, err)
		}
	}
}

func TestMustSubPanicsOnInvalidDir(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("mustSub(\"../static\") did not panic")
		}
	}()
	mustSub(static, "../static")
}

func TestServedHidesFilesUnderTestNamedDir(t *testing.T) {
	assets := served{fstest.MapFS{
		"js/app.js":            {Data: []byte("app")},
		"js/x.test.js/data.js": {Data: []byte("fixture")},
	}}
	for _, name := range []string{"js/x.test.js", "js/x.test.js/data.js"} {
		if _, err := fs.Stat(assets, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(%q) = %v, want fs.ErrNotExist", name, err)
		}
	}
	if _, err := fs.ReadFile(assets, "js/x.test.js/data.js"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile under a test-named directory = %v, want fs.ErrNotExist", err)
	}
	entries, err := fs.ReadDir(assets, "js")
	if err != nil || len(entries) != 1 || entries[0].Name() != "app.js" {
		t.Errorf("ReadDir(js) = %v, %v; want only app.js", entries, err)
	}
}
