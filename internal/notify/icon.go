package notify

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atif-1402/gitts/assets"
)

// IconPath writes data into dir under a content-hashed file name and returns
// that path.
//
// The hash is the point: notification servers cache images by path, so a user
// who replaces icons.file would otherwise keep seeing the old picture forever
// (section 6). If the file is already there, nothing is written.
func IconPath(dir string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("icon: empty content")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("icon dir: %w", err)
	}
	sum := sha256.Sum256(data)
	name := "icon-" + hex.EncodeToString(sum[:8]) + ".svg"
	path := filepath.Join(dir, name)

	if fi, err := os.Stat(path); err == nil && fi.Size() == int64(len(data)) {
		return path, nil
	}

	tmp, err := os.CreateTemp(dir, ".icon-*.tmp")
	if err != nil {
		return "", fmt.Errorf("icon temp: %w", err)
	}
	tmpName := tmp.Name()
	// A crash must not leave a half-written icon behind: write, close, then
	// rename into place.
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("icon write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("icon close: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("icon chmod: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("icon rename: %w", err)
	}
	return path, nil
}

// AppIcon extracts the embedded gitts icon (a green bell with an orange dot
// on a dark rounded square) into dir and returns its hashed path.
func AppIcon(dir string) (string, error) {
	return IconPath(dir, assets.IconSVG)
}

// FileIcon extracts the user's icons.file override into dir. An empty source
// means "no override", and the caller should use AppIcon instead.
func FileIcon(dir, source string) (string, error) {
	if source == "" {
		return "", fmt.Errorf("icon: no override configured")
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("read icon %s: %w", source, err)
	}
	return IconPath(dir, data)
}
