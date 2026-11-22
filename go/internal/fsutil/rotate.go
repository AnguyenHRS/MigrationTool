package fsutil

import (
	"fmt"
	"os"
)

// RotateLog keeps a log file small (phase 32e): when path is larger than maxBytes it becomes
// path.1, path.1 becomes path.2, and so on; the file is one of keep (the log itself and keep-1
// older ones), the oldest is deleted. Call it before the log is opened.
func RotateLog(path string, maxBytes int64, keep int) error {
	info, err := os.Stat(path)
	if err != nil || info.Size() <= maxBytes || keep < 2 {
		return nil
	}
	os.Remove(fmt.Sprintf("%s.%d", path, keep-1))
	for i := keep - 2; i >= 1; i-- {
		if err := os.Rename(fmt.Sprintf("%s.%d", path, i), fmt.Sprintf("%s.%d", path, i+1)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Rename(path, path+".1")
}
