//go:build !linux

package exe

import "errors"

func inMemory(path string) (string, func(), error) {
	return "", nil, errors.New("not needed on this kind of computer")
}
