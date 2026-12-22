package assets_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Bogdoing/search-dpi/search-dpi-go/core/assets"
)

func inputPath(parts ...string) string {
	all := append([]string{"..", "..", "testdata", "inputs"}, parts...)
	return filepath.Join(all...)
}

func normalizedInput(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(inputPath(parts...))
	if err != nil {
		t.Fatalf("ReadFile input %v: %v", parts, err)
	}
	// В рабочем дереве Windows core.autocrlf может дать CRLF; в git и в
	// встроенных ассетах файлы хранятся с LF.
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func TestAssetsGolden(t *testing.T) {
	lists, err := assets.URLs()
	if err != nil {
		t.Fatalf("URLs: %v", err)
	}
	wantNames := []string{"discord", "googlevideo", "youtube"}
	gotNames := make([]string, 0, len(lists))
	for _, list := range lists {
		gotNames = append(gotNames, list.Name)
	}
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("URLs names = %v, want %v (детерминированный порядок)", gotNames, wantNames)
	}
	for _, list := range lists {
		want := normalizedInput(t, "urls", list.Name+".txt")
		if list.Content != want {
			t.Fatalf("встроенный %s.txt не совпадает с testdata/inputs/urls/%s.txt", list.Name, list.Name)
		}
		if strings.Contains(list.Content, "\r") {
			t.Fatalf("встроенный %s.txt содержит CR", list.Name)
		}
		if strings.HasPrefix(list.Content, "\xef\xbb\xbf") {
			t.Fatalf("встроенный %s.txt содержит BOM", list.Name)
		}
		byShort, err := assets.ReadURL(list.Name)
		if err != nil || byShort != want {
			t.Fatalf("ReadURL(%q) = %q, %v", list.Name, byShort, err)
		}
		byLong, err := assets.ReadURL(list.Name + ".txt")
		if err != nil || byLong != want {
			t.Fatalf("ReadURL(%q.txt) = %q, %v", list.Name, byLong, err)
		}
	}

	config, err := assets.Config()
	if err != nil {
		t.Fatalf("Config: %v", err)
	}
	wantConfig := normalizedInput(t, "byebyedpi-config.txt")
	if config != wantConfig {
		t.Fatal("встроенный byebyedpi-config.txt не совпадает с testdata/inputs/byebyedpi-config.txt")
	}
	if strings.Contains(config, "\r") || strings.HasPrefix(config, "\xef\xbb\xbf") {
		t.Fatal("byebyedpi-config.txt должен быть UTF-8 без BOM и с LF")
	}

	if _, err := assets.ReadURL("nope"); err == nil {
		t.Fatal("ReadURL(unknown) должен вернуть ошибку")
	}
}
