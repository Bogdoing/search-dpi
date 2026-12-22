// Package version хранит версию и коммит сборки CLI. Значения задаются
// через -ldflags -X при сборке; по умолчанию это dev/unknown.
package version

import "strings"

var (
	// Version — версия сборки (например, 0.1.0).
	Version = "dev"
	// Commit — короткий или полный хэш коммита.
	Commit = "unknown"
)

// String возвращает строку для --version: "версия (коммит)".
func String() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		v = "dev"
	}
	c := strings.TrimSpace(Commit)
	if c == "" || c == "unknown" {
		return v
	}
	return v + " (" + c + ")"
}
