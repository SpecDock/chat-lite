package main

import (
	"io/fs"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

const workspaceOpenFlags = unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_NOCTTY

func openRegularWorkspace(root *os.Root, name string, flags int, mode os.FileMode) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(name, flags|workspaceOpenFlags, mode)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errInvalid
	}
	if err != nil {
		_ = f.Close()
		if flags&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL {
			_ = root.Remove(name)
		}
		return nil, nil, err
	}
	return f, info, nil
}

func setWorkspaceOwner(f *os.File, old fs.FileInfo) error {
	if old == nil {
		return nil
	}
	stat, ok := old.Sys().(*syscall.Stat_t)
	if !ok {
		return errInvalid
	}
	return f.Chown(int(stat.Uid), int(stat.Gid))
}

func chmodWorkspaceDir(root *os.Root, name string, mode os.FileMode) error {
	f, err := root.OpenFile(name, os.O_RDONLY|unix.O_DIRECTORY|workspaceOpenFlags, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Chmod(mode)
}
