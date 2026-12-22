// Package assets содержит встроенные данные: списки целей urls/*.txt и
// byebyedpi-config.txt. Один источник правды для ПК-CLI и Android-сборки:
// на ПК флаги --urls и --corpus могут переопределить эти данные, на Android
// они доступны без файловой системы.
package assets

import (
	"embed"
	"strings"
)

// ConfigPath — путь встроенного файла с примерами стратегий.
const ConfigPath = "byebyedpi-config.txt"

// FS — встроенная файловая система (urls/*.txt и byebyedpi-config.txt).
//
//go:embed urls/*.txt byebyedpi-config.txt
var FS embed.FS

// URLList — один встроенный список целей.
type URLList struct {
	// Name — имя группы (имя файла без .txt).
	Name string
	// Content — содержимое файла в UTF-8 с переводом строки \n.
	Content string
}

// URLs возвращает встроенные списки групп в детерминированном порядке имён.
func URLs() ([]URLList, error) {
	entries, err := FS.ReadDir("urls")
	if err != nil {
		return nil, err
	}
	out := make([]URLList, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		data, err := FS.ReadFile("urls/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, URLList{
			Name:    strings.TrimSuffix(e.Name(), ".txt"),
			Content: string(data),
		})
	}
	return out, nil
}

// ReadURL возвращает содержимое встроенного списка по имени группы
// (можно с .txt или без).
func ReadURL(name string) (string, error) {
	if !strings.HasSuffix(name, ".txt") {
		name += ".txt"
	}
	data, err := FS.ReadFile("urls/" + name)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// Config возвращает содержимое встроенного byebyedpi-config.txt (примеры
// стратегий с телефона; используется как корпус по умолчанию/для Android).
func Config() (string, error) {
	data, err := FS.ReadFile(ConfigPath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
