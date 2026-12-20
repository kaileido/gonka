package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"replayd/layout"
)

// copySnapshots copies the snapshots directory into destination through a ".partial" sibling, so a copy that stopped halfway is redone instead of used.
func copySnapshots(source, destination string) error {
	partial := destination + partialSuffix
	if err := os.RemoveAll(partial); err != nil {
		return fmt.Errorf("remove the unfinished copy %s: %w", partial, err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), layout.DirPerm); err != nil {
		return err
	}
	if err := copyTree(source, partial); err != nil {
		return fmt.Errorf("copy snapshots from %s: %w", source, err)
	}
	return os.Rename(partial, destination)
}

// copyTree copies the directory source into destination; source is only read.
func copyTree(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, layout.DirPerm)
		}
		return copyFile(path, target)
	})
}

func copyFile(source, destination string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_EXCL, layout.FilePerm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}
