package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// errUnsafeEntry marks a directory entry that confinement refuses (symlink,
// reparse point, non-regular file or hard link).
var errUnsafeEntry = errors.New("unsafe entry")

func resolvedWorldRoot(world string) (string, error) {
	clean := filepath.Clean(world)
	root, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("world path %s is not a directory", root)
	}
	return root, nil
}

func underRoot(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// confinedDir resolves an existing directory chain under the world, refusing
// linked/junctioned components and escapes.
func confinedDir(world string, parts ...string) (string, error) {
	root, err := resolvedWorldRoot(world)
	if err != nil {
		return "", err
	}
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("invalid directory component %q", part)
		}
		next := filepath.Join(cur, part)
		li, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", fmt.Errorf("%w: %s is not a plain directory", errUnsafeEntry, next)
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", err
		}
		if !underRoot(root, resolved) {
			return "", fmt.Errorf("%w: %s escapes world", errUnsafeEntry, resolved)
		}
		cur = resolved
	}
	return cur, nil
}

// confinedCreateDir resolves or creates a confined directory chain one
// component at a time, refusing links/junctions at every step.
func confinedCreateDir(world string, parts ...string) (string, error) {
	root, err := resolvedWorldRoot(world)
	if err != nil {
		return "", err
	}
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("invalid directory component %q", part)
		}
		next := filepath.Join(cur, part)
		if _, err := os.Lstat(next); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			if mkErr := os.Mkdir(next, 0o755); mkErr != nil {
				return "", mkErr
			}
		}
		li, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", fmt.Errorf("%w: %s is not a plain directory", errUnsafeEntry, next)
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", err
		}
		if !underRoot(root, resolved) {
			return "", fmt.Errorf("%w: %s escapes world", errUnsafeEntry, resolved)
		}
		cur = resolved
	}
	return cur, nil
}

// confinedFile verifies that name is a plain regular single-link file directly
// inside the resolved dir and returns its path/FileInfo.
func confinedFile(dir, name string) (string, os.FileInfo, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", nil, fmt.Errorf("%w: invalid name %q", errUnsafeEntry, name)
	}
	full := filepath.Join(dir, name)
	li, err := os.Lstat(full)
	if err != nil {
		return "", nil, err
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasExtraLink(full) {
		return "", nil, fmt.Errorf("%w: %s is not a plain regular file", errUnsafeEntry, name)
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", nil, err
	}
	if !underRoot(dir, resolved) {
		return "", nil, fmt.Errorf("%w: %s escapes directory", errUnsafeEntry, resolved)
	}
	return full, li, nil
}
