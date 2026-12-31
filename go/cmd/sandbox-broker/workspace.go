package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

const (
	workspaceReadLimit  = 20 << 20
	workspaceWriteLimit = 100 << 20
	workspaceIOTimeout  = 2 * time.Minute
)

var (
	errWorkspaceTooLarge = errors.New("workspace file exceeds size limit")
	errWorkspaceBody     = errors.New("invalid workspace write body")
)

type workspaceEntry struct {
	Name string      `json:"name"`
	Size int64       `json:"size"`
	Mode os.FileMode `json:"mode"`
}

func workspaceMetadata(info fs.FileInfo) workspaceEntry {
	return workspaceEntry{Name: info.Name(), Size: info.Size(), Mode: info.Mode()}
}

func validWorkspacePath(rel string) bool {
	if len(rel) > 4095 || rel == "." || !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if len(part) > 255 {
			return false
		}
	}
	return true
}

func (b *broker) serveWorkspace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errJSON{Error: "method not allowed"})
		return
	}
	op, _ := strings.CutPrefix(r.URL.Path, "/workspace/")
	keys := []string{"id", "path"}
	switch op {
	case "stat":
		keys = append(keys, "follow")
	case "read":
		keys = append(keys, "limit")
	case "write":
		keys = append(keys, "kind", "parents")
	case "list":
	default:
		writeJSON(w, http.StatusNotFound, errJSON{Error: "not found"})
		return
	}
	q, err := workerQuery(r, keys...)
	id, rel := q.Get("id"), q.Get("path")
	if err != nil || !jobIDPattern.MatchString(id) || !validWorkspacePath(rel) ||
		(q.Has("follow") && q.Get("follow") != "1") || (q.Has("parents") && q.Get("parents") != "1") {
		writeWorkspaceError(w, errInvalid)
		return
	}
	var limit int64
	switch op {
	case "list":
		if rel != "input" && rel != "output" {
			writeWorkspaceError(w, errInvalid)
			return
		}
	case "read":
		limit, err = strconv.ParseInt(q.Get("limit"), 10, 64)
		if err != nil || limit <= 0 || limit > workspaceReadLimit {
			writeWorkspaceError(w, errInvalid)
			return
		}
	case "write":
		kind := q.Get("kind")
		if (kind == "input" && (path.Dir(rel) != "input" || q.Has("parents"))) ||
			(kind == "file" && (rel == "input" || strings.HasPrefix(rel, "input/"))) ||
			(kind != "input" && kind != "file") {
			writeWorkspaceError(w, errInvalid)
			return
		}
		if r.ContentLength > workspaceWriteLimit {
			writeWorkspaceError(w, errWorkspaceTooLarge)
			return
		}
	}

	// Unlike session ensure, a filesystem call never creates a table entry,
	// provisions storage, starts a container, or refreshes its lifetime.
	sessions.mu.Lock()
	item := sessions.items[id]
	sessions.mu.Unlock()
	if item == nil {
		writeWorkspaceError(w, errGone)
		return
	}
	if lockSession(r.Context(), item) != nil {
		return
	}
	defer unlockSession(item)
	if item.container == "" || item.unavailable != "" || !item.expires.After(time.Now()) {
		writeWorkspaceError(w, errGone)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	state, err := b.eng.inspectSession(ctx, item.container)
	cancel()
	if err != nil || state == nil || !state.Running {
		writeWorkspaceError(w, errGone)
		return
	}
	root, err := openSessionWorkspace(id)
	if err != nil {
		writeWorkspaceError(w, errGone)
		return
	}
	defer root.Close()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(workspaceIOTimeout))

	switch op {
	case "stat":
		stat := root.Lstat
		if q.Has("follow") {
			stat = root.Stat
		}
		var info fs.FileInfo
		info, err = stat(rel)
		if err == nil {
			writeJSON(w, http.StatusOK, workspaceMetadata(info))
		}
	case "list":
		err = listWorkspace(w, root, rel)
	case "read":
		err = readWorkspace(w, root, rel, limit)
	case "write":
		err = writeWorkspace(w, r, root, rel, q.Has("parents"))
		if err == nil {
			w.WriteHeader(http.StatusOK)
		}
	}
	if err != nil && r.Context().Err() == nil {
		writeWorkspaceError(w, err)
	}
}

func openSessionWorkspace(id string) (*os.Root, error) {
	base, err := os.OpenRoot(sessionRoot)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	info, err := base.Lstat(id)
	if err != nil || !info.IsDir() {
		return nil, errGone
	}
	return base.OpenRoot(id)
}

func listWorkspace(w http.ResponseWriter, root *os.Root, rel string) error {
	info, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errInvalid
	}
	entries, err := fs.ReadDir(root.FS(), rel)
	if err != nil {
		return err
	}
	result := make([]workspaceEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		result = append(result, workspaceMetadata(info))
	}
	writeJSON(w, http.StatusOK, result)
	return nil
}

func readWorkspace(w http.ResponseWriter, root *os.Root, rel string, limit int64) error {
	// Do not open known special files, even with nonblocking flags. The open
	// helper independently checks the descriptor before any read.
	before, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return errInvalid
	}
	f, info, err := openRegularWorkspace(root, rel, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	size := info.Size()
	if size < 0 || size > limit {
		return errWorkspaceTooLarge
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.CopyN(w, f, size); err != nil {
		// The stream must not appear complete to the client after a short read.
		panic(http.ErrAbortHandler)
	}
	return nil
}

func writeWorkspace(w http.ResponseWriter, r *http.Request, root *os.Root, rel string, parents bool) error {
	if _, err := checkWorkspaceWritePath(root, rel, parents); err != nil {
		return err
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(workspaceIOTimeout))
	body := http.MaxBytesReader(w, r.Body, workspaceWriteLimit)
	// Stage directly under the quota-provisioned session root (not /tmp or
	// an untrusted target parent). Never truncate or chmod the old inode.
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := ".workspace-upload-" + hex.EncodeToString(nonce[:])
	if name == rel {
		return errInvalid
	}
	f, _, err := openRegularWorkspace(root, name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	defer f.Close()
	// Use fixed memory, distinguish network/body errors from write failures,
	// and require EOF before touching the destination or creating its parents.
	if err := copyWorkspaceBody(r.Context(), f, body, r.ContentLength); err != nil {
		return err
	}
	old, err := checkWorkspaceWritePath(root, rel, parents)
	if err != nil {
		return err
	}
	if err := setWorkspaceOwner(f, old); err != nil {
		return err
	}
	if err := f.Chmod(0644); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := r.Context().Err(); err != nil {
		return err
	}
	var created []string
	if parents {
		created, err = mkdirWorkspaceParents(root, rel)
	}
	committed := false
	defer func() {
		if !committed {
			for i := len(created) - 1; i >= 0; i-- {
				_ = root.Remove(created[i])
			}
		}
	}()
	if err != nil {
		return err
	}
	if _, err := checkWorkspaceWritePath(root, rel, false); err != nil {
		return err
	}
	if err := r.Context().Err(); err != nil {
		return err
	}
	if err := root.Rename(name, rel); err != nil {
		return err
	}
	committed = true
	return nil
}

func copyWorkspaceBody(ctx context.Context, dst *os.File, src io.Reader, contentLength int64) error {
	buf := make([]byte, 32<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := src.Read(buf)
		if readErr != nil && readErr != io.EOF {
			var oversized *http.MaxBytesError
			if errors.As(readErr, &oversized) {
				return errWorkspaceTooLarge
			}
			return errWorkspaceBody
		}
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return err
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			if contentLength >= 0 && total != contentLength {
				return errWorkspaceBody
			}
			return ctx.Err()
		}
	}
}

func checkWorkspaceWritePath(root *os.Root, rel string, parents bool) (fs.FileInfo, error) {
	parts := strings.Split(rel, "/")
	for i := range parts {
		leaf := i == len(parts)-1
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if errors.Is(err, os.ErrNotExist) && (leaf || parents) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if (leaf && !info.Mode().IsRegular()) || (!leaf && !info.IsDir()) {
			return nil, errInvalid
		}
		if leaf {
			return info, nil
		}
	}
	return nil, errInvalid
}

func mkdirWorkspaceParents(root *os.Root, rel string) ([]string, error) {
	parts := strings.Split(rel, "/")
	var created []string
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		info, err := root.Lstat(dir)
		if err == nil && info.IsDir() {
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return created, errInvalid
		}
		if err := root.Mkdir(dir, 0700); err != nil {
			return created, err
		}
		created = append(created, dir)
		if err := chmodWorkspaceDir(root, dir, 0777); err != nil {
			return created, err
		}
	}
	return created, nil
}

func writeWorkspaceError(w http.ResponseWriter, err error) {
	code, message := http.StatusInternalServerError, "workspace operation failed"
	switch {
	case errors.Is(err, errInvalid), errors.Is(err, errWorkspaceBody):
		code, message = http.StatusBadRequest, "invalid workspace request"
	case errors.Is(err, errGone):
		code, message = http.StatusConflict, "sandbox workspace unavailable"
	case errors.Is(err, os.ErrNotExist):
		code, message = http.StatusNotFound, "workspace path not found"
	case errors.Is(err, errWorkspaceTooLarge):
		code, message = http.StatusRequestEntityTooLarge, "workspace size limit exceeded"
	}
	writeJSON(w, code, errJSON{Error: message})
}
