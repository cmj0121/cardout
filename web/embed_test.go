package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
)

// diskFiles lists the regular files under web/static that //go:embed takes (it
// leaves out names starting with "." or "_").
func diskFiles(t *testing.T) []string {
	t.Helper()
	var files []string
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
		if !d.IsDir() {
			files = append(files, name)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk static: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("static holds no files")
	}
	return files
}

// assetFiles lists every regular file of the embedded tree.
func assetFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(Assets(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files = append(files, name)
		return nil
	})
	if err != nil {
		t.Fatalf("walk assets: %v", err)
	}
	return files
}

// The tests live in web/tests: a test or a test fixture under static would be
// embedded and served, so none may sit there.
func TestAssetsHoldNoTestFile(t *testing.T) {
	for _, name := range assetFiles(t) {
		for _, elem := range strings.Split(name, "/") {
			if strings.HasSuffix(elem, ".test.js") || elem == "tests" || elem == "testdata" {
				t.Errorf("Assets() holds the test file %q", name)
			}
		}
	}
}

func TestAssetsAreTheStaticDirAsIs(t *testing.T) {
	assets := Assets()
	want := diskFiles(t)
	if got := assetFiles(t); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Assets() files = %v, want %v", got, want)
	}
	for _, name := range want {
		disk, err := os.ReadFile("static/" + name)
		if err != nil {
			t.Fatalf("read %q from disk: %v", name, err)
		}
		if b, err := fs.ReadFile(assets, name); err != nil || string(b) != string(disk) {
			t.Errorf("ReadFile(%q) = %d bytes, %v; want %d bytes", name, len(b), err, len(disk))
		}
	}
}

func TestAssetsOverHTTP(t *testing.T) {
	h := http.FileServerFS(Assets())
	for _, name := range diskFiles(t) {
		if name == "index.html" {
			continue // FileServer redirects it to "/"
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+name, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET /%s = %d, want 200", name, rec.Code)
		}
	}
}

func TestAssetsContainsStaticFiles(t *testing.T) {
	assets := Assets()
	for _, name := range []string{"index.html", "app.js", "css/tokens.css", "css/oauth.css", "logo.svg", "vendor/marked/marked.esm.js", "vendor/marked/LICENSE", "js/lib/i18n.js", "js/views/board.js", "js/locales/en.js", "js/locales/zh-TW.js"} {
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
