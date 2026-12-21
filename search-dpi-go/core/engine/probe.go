package engine

import (
	"context"
	"fmt"
	"time"
)

// DefaultProbeTimeout — сколько ждать завершения Probe, если у ctx нет дедлайна.
const DefaultProbeTimeout = 3 * time.Second

// Probe быстро проверяет, принимает ли бинарник указанные ключи: запускает
// binary <flags...> --help и считает ключи поддерживаемыми, если процесс
// завершился с кодом 0. Так определяется, например, наличие --md5sig.
// ctx ограничивает ожидание; по отмене/таймауту процесс завершается.
func Probe(ctx context.Context, launcher ProcessLauncher, binary string, flags ...string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	args := make([]string, 0, len(flags)+1)
	args = append(args, flags...)
	args = append(args, "--help")
	if launcher == nil {
		launcher = ExecLauncher{}
	}
	p, err := launcher.Launch(LaunchSpec{Path: binary, Args: args})
	if err != nil {
		return false, fmt.Errorf("engine: проверка %s: %w", binary, err)
	}
	defer func() { _ = p.Close() }()

	waitCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, DefaultProbeTimeout)
		defer cancel()
	}
	select {
	case <-p.Done():
		return p.ExitCode() == 0, nil
	case <-waitCtx.Done():
		_ = stopProcess(p, DefaultStopTimeout)
		return false, waitCtx.Err()
	}
}
