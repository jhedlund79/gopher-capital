package logging

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// RotateDir rotates every *.log file in dir that is larger than maxBytes:
// the content is gzipped to name.1.gz (older copies shift to .2.gz …,
// keeping keep of them) and the file is truncated in place. Truncating
// (not renaming) matters because launchd keeps the file open for the
// server's stdout/stderr and writes in append mode. It returns the files
// it rotated.
func RotateDir(dir string, maxBytes int64, keep int) ([]string, error) {
	if dir == "" || maxBytes <= 0 {
		return nil, nil
	}
	if keep < 1 {
		keep = 1
	}
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var done []string
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() <= maxBytes {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if err := rotate(path, keep); err != nil {
			return done, fmt.Errorf("rotate %s: %w", e.Name(), err)
		}
		done = append(done, e.Name())
	}
	return done, nil
}

func rotate(path string, keep int) error {
	// Shift older archives: .keep is dropped, .n becomes .n+1.
	_ = os.Remove(fmt.Sprintf("%s.%d.gz", path, keep))
	for i := keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d.gz", path, i), fmt.Sprintf("%s.%d.gz", path, i+1))
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := path + ".1.gz.partial"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	if _, err := io.Copy(zw, src); err != nil {
		zw.Close()
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := zw.Close(); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path+".1.gz"); err != nil {
		return err
	}
	// Lines written between the copy and the truncate are lost; at one
	// rotation per 50 MB that is an acceptable trade for not touching the
	// file descriptor launchd holds.
	return os.Truncate(path, 0)
}
