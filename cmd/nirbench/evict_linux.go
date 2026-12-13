//go:build linux

package main

import (
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// evictPageCache просит ядро выбросить из страничного кэша все файлы каталога
// (posix_fadvise DONTNEED, права root не нужны). Нужен, чтобы прогон начинался
// с «холодного» кэша: страницы, оставшиеся от загрузки или прошлых прогонов,
// иначе обслуживали бы чтения мимо ограничения памяти cgroup.
func evictPageCache(dirs ...string) (files int, err error) {
	for _, dir := range dirs {
		err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			files++
			return unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED)
		})
		if err != nil {
			return files, err
		}
	}
	return files, nil
}
