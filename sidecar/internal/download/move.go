package download

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func isDenied(err error) bool {
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, os.ErrPermission)
}

// openPart creates finalPath+".part". Shared music directories reject that extension,
// so a permission error falls back to scratch (the app cache).
func openPart(finalPath, scratch string) (*os.File, string, error) {
	part := finalPath + ".part"
	f, err := os.Create(part)
	if err == nil {
		return f, part, nil
	}
	if !isDenied(err) || scratch == "" {
		return nil, "", err
	}
	first := err
	if mkErr := os.MkdirAll(scratch, 0o755); mkErr != nil {
		return nil, "", first
	}
	part = filepath.Join(scratch, filepath.Base(finalPath)+".part")
	f, err = os.Create(part)
	if err != nil {
		return nil, "", first
	}
	return f, part, nil
}

// moveFile renames src onto dst. A cross-device rename is copied and the source removed.
func moveFile(src, dst string) error {
	return moveFileRename(src, dst, os.Rename)
}

func moveFileRename(src, dst string, rename func(string, string) error) error {
	if err := rename(src, dst); err == nil {
		return nil
	} else if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	_ = os.Remove(src)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}

// commitDownload places src at dst. If dst cannot be created, and privateDir is a
// different directory, the file goes there instead. fallback is true in that case.
// src is consumed on every path (moved, or removed when the commit fails).
func commitDownload(src, dst, privateDir string) (saved string, fallback bool, err error) {
	if err = moveFile(src, dst); err == nil {
		return dst, false, nil
	}
	denied := isDenied(err)
	if !denied {
		_ = os.Remove(src)
		return "", false, err
	}
	altDir := privateDir
	if altDir == "" || filepath.Clean(altDir) == filepath.Clean(filepath.Dir(dst)) {
		_ = os.Remove(src)
		return "", false, err
	}
	if mkErr := os.MkdirAll(altDir, 0o755); mkErr != nil {
		_ = os.Remove(src)
		return "", false, err
	}
	alt := filepath.Join(altDir, filepath.Base(dst))
	if err2 := moveFile(src, alt); err2 != nil {
		_ = os.Remove(src)
		return "", false, err
	}
	return alt, true, nil
}
