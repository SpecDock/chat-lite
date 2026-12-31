//go:build !linux

package main

import (
	"io/fs"
	"os"
)

func openRegularWorkspace(*os.Root, string, int, os.FileMode) (*os.File, fs.FileInfo, error) {
	return nil, nil, errGone
}

func setWorkspaceOwner(*os.File, fs.FileInfo) error { return errGone }

func chmodWorkspaceDir(*os.Root, string, os.FileMode) error { return errGone }
