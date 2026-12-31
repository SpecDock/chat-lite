package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
)

const (
	maxWorkspaceRead  = 20 << 20
	maxWorkspaceWrite = 100 << 20
)

// WorkspaceEntry is the file metadata returned by broker stat and list calls.
// Mode is the Go FileMode bitmask, not the operating system's stat mode.
type WorkspaceEntry struct {
	FileName string      `json:"name"`
	FileSize int64       `json:"size"`
	FileMode os.FileMode `json:"mode"`
}

func (e WorkspaceEntry) Name() string      { return e.FileName }
func (e WorkspaceEntry) Size() int64       { return e.FileSize }
func (e WorkspaceEntry) Mode() os.FileMode { return e.FileMode }
func (e WorkspaceEntry) IsDir() bool       { return e.FileMode.IsDir() }

// Info returns the metadata already received with the directory listing.
func (e WorkspaceEntry) Info() (WorkspaceEntry, error) { return e, nil }

func WorkspaceStat(ctx context.Context, id, path string, follow bool) (WorkspaceEntry, error) {
	var entry WorkspaceEntry
	query := workspaceQuery(id, path)
	if follow {
		query.Set("follow", "1")
	}
	raw, err := postWorkspace(ctx, "/workspace/stat", query, nil, "", 64<<10)
	if err != nil {
		return entry, err
	}
	if err := json.Unmarshal(raw, &entry); err != nil {
		return entry, errors.New("表格沙箱返回了无效文件信息")
	}
	return entry, nil
}

func WorkspaceList(ctx context.Context, id, path string) ([]WorkspaceEntry, error) {
	raw, err := postWorkspace(ctx, "/workspace/list", workspaceQuery(id, path), nil, "", 8<<20)
	if err != nil {
		return nil, err
	}
	var entries []WorkspaceEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, errors.New("表格沙箱返回了无效文件列表")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func WorkspaceRead(ctx context.Context, id, path string, limit int64) ([]byte, error) {
	if limit <= 0 || limit > maxWorkspaceRead {
		return nil, errors.New("文件读取大小限制无效")
	}
	query := workspaceQuery(id, path)
	query.Set("limit", strconv.FormatInt(limit, 10))
	return postWorkspace(ctx, "/workspace/read", query, nil, "", limit)
}

func WorkspaceWrite(ctx context.Context, id, path string, body []byte, input, parents bool) error {
	if len(body) > maxWorkspaceWrite {
		return errors.New("工作区文件不能超过 100MB")
	}
	query := workspaceQuery(id, path)
	if input {
		query.Set("kind", "input")
	} else {
		query.Set("kind", "file")
		if parents {
			query.Set("parents", "1")
		}
	}
	_, err := postWorkspace(ctx, "/workspace/write", query, body, "application/octet-stream", 64<<10)
	return err
}

func workspaceQuery(id, path string) url.Values {
	return url.Values{"id": {id}, "path": {path}}
}

func postWorkspace(ctx context.Context, endpoint string, query url.Values, body []byte, contentType string, limit int64) ([]byte, error) {
	client, err := sandboxClient()
	if err != nil {
		return nil, err
	}
	res, err := client.post(ctx, endpoint, query, body, contentType)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		// Drain small errors to allow transport reuse.
		raw, _ := readBoundedResponse(res.Body, 64<<10)
		switch res.StatusCode {
		case http.StatusNotFound:
			return nil, os.ErrNotExist
		case http.StatusConflict:
			return nil, errors.New("容器已回收")
		case http.StatusRequestEntityTooLarge:
			return nil, errors.New("文件超过大小限制")
		}
		return nil, brokerError(res.StatusCode, raw)
	}
	return readBoundedResponse(res.Body, limit)
}
