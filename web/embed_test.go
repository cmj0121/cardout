package web

import (
	"io/fs"
	"testing"
)

func TestAssetsContainsStaticFiles(t *testing.T) {
	assets := Assets()
	for _, name := range []string{"index.html", "app.js", "style.css", "logo.svg"} {
		if _, err := fs.Stat(assets, name); err != nil {
			t.Errorf("Assets() missing %q: %v", name, err)
		}
	}
}
