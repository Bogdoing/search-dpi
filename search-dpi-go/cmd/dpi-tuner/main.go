// Команда dpi-tuner — консольный интерфейс подбора параметров ByeDPI.
package main

import (
	"os"

	"github.com/Bogdoing/search-dpi/search-dpi-go/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
