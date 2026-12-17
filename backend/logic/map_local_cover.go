package logic

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"l4d2-manager-next/consts"
)

func localMapCoverPath(digest string) string {
	return filepath.Join(consts.ManagerDataPath, "map-library", "covers", digest+".jpg")
}

func saveLocalMapCover(digest string, data []byte) error {
	path := localMapCoverPath(digest)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return atomicWriteFile(path, data, 0600)
}

func ReadCachedLocalMapCover(digest string) ([]byte, error) {
	if len(digest) != sha256.Size*2 {
		return nil, os.ErrNotExist
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return nil, os.ErrNotExist
	}
	path := localMapCoverPath(digest)
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > maxGalleryImageBytes {
		return nil, os.ErrNotExist
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(st, opened) || !opened.Mode().IsRegular() || opened.Size() != st.Size() {
		return nil, os.ErrNotExist
	}
	data, err := io.ReadAll(io.LimitReader(file, maxGalleryImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxGalleryImageBytes || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return nil, os.ErrNotExist
	}
	return data, nil
}
