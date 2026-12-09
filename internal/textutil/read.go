package textutil

import (
	"fmt"
	"io"
	"os"
)

// ReadPrefix reads up to limit bytes and reports whether more data exists.
func ReadPrefix(path string, limit int) ([]byte, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)))
	if err != nil {
		return nil, false, err
	}
	var extra [1]byte
	n, err := f.Read(extra[:])
	if err != nil && err != io.EOF {
		return nil, false, err
	}
	return data, n != 0, nil
}

func ReadDefinition(path string, limit int) ([]byte, error) {
	data, extra, err := ReadPrefix(path, limit)
	if extra {
		return nil, fmt.Errorf("%s exceeds the %d byte definition limit", path, limit)
	}
	return data, err
}
