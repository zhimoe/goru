package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/zhimoe/goru/internal/config"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/store"
	"github.com/zhimoe/goru/internal/tools"
	"github.com/zhimoe/goru/internal/workspace"
)

func (r *Runtime) FilesEnabled() bool { return r.filesEnabled }

var ErrInvalidFilename = errors.New("expected a plain filename")

func (r *Runtime) Upload(ctx context.Context, sid, name string, data []byte) (protocol.Artifact, error) {
	var a protocol.Artifact
	if !r.filesEnabled || config.IsReadOnlyMode(r.Policy.SessionMode(sid)) {
		return a, os.ErrPermission
	}
	if _, err := r.Store.GetSession(ctx, sid); err != nil {
		return a, err
	}
	if len(name) > 180 || strings.TrimSpace(name) == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 || !filepath.IsLocal(name) {
		return a, ErrInvalidFilename
	}
	if len(data) > workspace.MaxFileBytes {
		return a, fmt.Errorf("upload exceeds %d bytes", workspace.MaxFileBytes)
	}
	root, err := os.OpenRoot(r.Config.Workspace)
	if err != nil {
		return a, err
	}
	defer root.Close()
	id := uuid.New().String()
	// A fresh directory prevents uploads from replacing project files or
	// activating configuration or scripts through their original filename.
	dir := "goru-upload-" + id
	if err := root.Mkdir(dir, 0700); err != nil {
		return a, err
	}
	path := filepath.Join(dir, name)
	a = protocol.Artifact{ID: id, SessionID: sid, Name: name, Path: filepath.ToSlash(path), Kind: "input", Size: len(data), SHA256: store.HashBytes(data), CreatedAt: time.Now().UTC()}
	if err = workspace.Replace(root, path, workspace.Image{Exists: true, Mode: 0600, Data: data}); err == nil {
		err = r.Store.SaveArtifact(ctx, a, data)
	}
	if err != nil {
		_ = root.Remove(path)
		_ = root.Remove(dir)
		return protocol.Artifact{}, err
	}
	return a, nil
}

func (r *Runtime) registerArtifactTool() {
	r.Registry.MustRegister(&tools.FuncTool{
		ToolName: "publish_artifact", ToolDesc: "Publish a generated workspace file for download in the current Web session. Call after creating a requested deliverable.",
		Risk: protocol.RiskWrite, ToolParams: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "required": []string{"path"}},
		ExecuteFn: func(ctx context.Context, args map[string]any) (string, error) {
			sid := sessionIDFromCtx(ctx)
			if _, err := r.Store.GetSession(ctx, sid); err != nil {
				return "", err
			}
			p, _ := args["path"].(string)
			rel, err := workspace.Relative(r.Config.Workspace, p)
			if err != nil {
				return "", err
			}
			root, err := os.OpenRoot(r.Config.Workspace)
			if err != nil {
				return "", err
			}
			defer root.Close()
			img, err := workspace.Read(root, rel)
			if err != nil {
				return "", err
			}
			if !img.Exists {
				return "", os.ErrNotExist
			}
			a := protocol.Artifact{ID: uuid.New().String(), SessionID: sid, Name: filepath.Base(rel), Path: filepath.ToSlash(rel), Kind: "output", Size: len(img.Data), SHA256: store.HashBytes(img.Data), CreatedAt: time.Now().UTC()}
			if err := r.Store.SaveArtifact(ctx, a, img.Data); err != nil {
				return "", err
			}
			return protocol.MarshalJSONString(a), nil
		},
	})
}
