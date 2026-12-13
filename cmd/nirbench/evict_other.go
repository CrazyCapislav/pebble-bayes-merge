//go:build !linux

package main

import "errors"

func evictPageCache(dirs ...string) (int, error) {
	return 0, errors.New("сброс страничного кэша поддерживается только в Linux")
}
