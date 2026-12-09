package tools

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type fileTarget struct {
	root      *os.Root
	requested string
	name      string
	info      os.FileInfo
	data      []byte
}

func openFileTarget(workspace, name string) (*fileTarget, error) {
	abs, err := resolvePath(workspace, name)
	if err != nil {
		return nil, err
	}
	realWorkspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(realWorkspace)
	if err != nil {
		return nil, err
	}
	target := &fileTarget{root: root, requested: abs}
	target.name, err = target.resolvedName()
	if err == nil {
		target.info, target.data, err = readFileSnapshot(root, target.name)
	}
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return target, nil
}

func (t *fileTarget) resolvedName() (string, error) {
	name, err := filepath.Rel(t.root.Name(), evalNearest(t.requested))
	if err != nil || !within(t.root.Name(), filepath.Join(t.root.Name(), name)) {
		return "", fmt.Errorf("path %q resolves outside the workspace", t.requested)
	}
	return name, nil
}

func readFileSnapshot(root *os.Root, name string) (os.FileInfo, []byte, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%q is not a regular file", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(info, stat) {
		return nil, nil, fmt.Errorf("%q changed while being opened", name)
	}
	data, err := io.ReadAll(f)
	return stat, data, err
}

// Serialize the verification and publication of writes from concurrent tools.
var fileWriteMu sync.Mutex

func (t *fileTarget) write(ctx context.Context, content string) error {
	dir := filepath.Dir(t.name)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp := filepath.Join(dir, ".aglet-"+rand.Text())
	mode := os.FileMode(0o644)
	if t.info != nil {
		mode = 0o600
	}
	file, err := t.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer t.root.Remove(temp)
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		return err
	}
	if t.info != nil {
		if err := file.Chmod(t.info.Mode().Perm()); err != nil {
			return err
		}
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}

	fileWriteMu.Lock()
	defer fileWriteMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := t.verify(); err != nil {
		return err
	}
	if t.info == nil {
		// Link publishes the complete file without replacing a concurrent creation.
		if err := t.root.Link(temp, t.name); errors.Is(err, os.ErrExist) {
			return t.changed()
		} else {
			return err
		}
	}
	return t.root.Rename(temp, t.name)
}

func (t *fileTarget) changed() error {
	return fmt.Errorf("%q changed after the diff was prepared; read it again before retrying", t.requested)
}

// verify checks that the target shown in an approval is still current.
func (t *fileTarget) verify() error {
	rootInfo, err := t.root.Stat(".")
	if err != nil {
		return err
	}
	currentRoot, err := os.Stat(t.root.Name())
	if err != nil || !os.SameFile(rootInfo, currentRoot) {
		return t.changed()
	}
	name, err := t.resolvedName()
	if err != nil {
		return err
	}
	if name != t.name {
		return t.changed()
	}
	info, data, err := readFileSnapshot(t.root, name)
	if err != nil {
		return err
	}
	if t.info == nil && info == nil {
		return nil
	}
	if t.info == nil || info == nil || !os.SameFile(t.info, info) ||
		t.info.Mode() != info.Mode() || !t.info.ModTime().Equal(info.ModTime()) || !bytes.Equal(t.data, data) {
		return t.changed()
	}
	return nil
}
