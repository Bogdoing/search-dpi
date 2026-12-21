"""Лаунчер для поиска: python dpi_tuner.py search ... (сборка через PyInstaller)."""
from __future__ import annotations

import os
import shutil
import subprocess
import sys
from pathlib import Path

ARGS = [
    "dpi_tuner.py",
    "search",
    "--ciadpi", r".\byedpi-win\ciadpi.exe",
    "--urls", r".\urls",
    "--corpus", r".\byebyedpi-config.txt",
    "--corpus-budget", "400",
]


def base_dir() -> Path:
    if getattr(sys, "frozen", False):
        return Path(sys.executable).resolve().parent
    return Path(__file__).resolve().parent


def find_python() -> list[str] | None:
    candidates: list[list[str]] = []
    for name in ("python", "python3"):
        path = shutil.which(name)
        if path:
            candidates.append([path])
    if os.name == "nt":
        py = shutil.which("py")
        if py:
            candidates.append([py, "-3"])
    for cmd in candidates:
        try:
            r = subprocess.run(cmd + ["-c", "import sys; print(sys.version_info[0])"],
                               capture_output=True, text=True, timeout=10)
        except OSError:
            continue
        if r.returncode == 0 and r.stdout.strip() == "3":
            return cmd
    return None


def main() -> int:
    cwd = base_dir()
    script = cwd / "dpi_tuner.py"
    if not script.exists():
        print(f"Не найден {script}. Положите exe рядом с dpi_tuner.py.")
        return 1

    python = find_python()
    if not python:
        print("Не найден Python 3 (python/python3/py -3).")
        return 1

    cmd = python + ARGS + sys.argv[1:]
    print("Запуск:", " ".join(cmd))
    print("Каталог:", cwd)
    try:
        rc = subprocess.call(cmd, cwd=cwd)
    except KeyboardInterrupt:
        return 130
    except OSError as e:
        print(f"Ошибка запуска: {e}")
        return 1

    if os.name == "nt" and sys.stdin is not None and sys.stdin.isatty():
        try:
            input("Готово. Нажмите Enter для закрытия...")
        except EOFError:
            pass
    return rc


if __name__ == "__main__":
    raise SystemExit(main())
