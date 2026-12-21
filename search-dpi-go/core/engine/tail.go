package engine

import (
	"strings"
	"sync"
)

const (
	// stderrTailLimit — сколько последних символов stderr показывать в ошибке.
	stderrTailLimit = 300
	// stderrBufferLimit — сколько байт stderr хранить до обрезки.
	// Хвоста хватает на 300 многобайтовых символов UTF-8.
	stderrBufferLimit = 64 << 10
)

// tailBuffer потокобезопасно хранит последние max байт записанного вывода.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newTailBuffer(max int) *tailBuffer {
	return &tailBuffer{max: max}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		return len(p), nil
	}
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append(b.buf[:0], b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

// Tail отдаёт последние limit символов без крайних пробелов.
// Аналог dpi_tuner.Engine._stderr: decode("utf-8", "replace").strip()[-300:].
func (b *tailBuffer) Tail(limit int) string {
	b.mu.Lock()
	data := append([]byte(nil), b.buf...)
	b.mu.Unlock()
	text := strings.TrimSpace(strings.ToValidUTF8(string(data), "\uFFFD"))
	runes := []rune(text)
	if len(runes) > limit {
		runes = runes[len(runes)-limit:]
	}
	return string(runes)
}
