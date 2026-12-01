package web

import (
	"io/fs"
	"testing"
)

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
