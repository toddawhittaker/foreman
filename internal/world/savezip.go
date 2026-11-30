package world

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Refusals of an uploaded save zip (SPEC 14.5, 14.6).
var (
	ErrNotZip      = errors.New("this file is not a zip file")
	ErrUnsafeEntry = errors.New("this zip file holds an entry with an unsafe name, so it was refused")
)

// UnpackLimitError refuses a zip whose entries state they unpack to more
// than Limit bytes (SPEC 14.6).
type UnpackLimitError struct{ Limit uint64 }

func (e UnpackLimitError) Error() string {
	return fmt.Sprintf("this zip file would unpack to more than %d bytes, so it was refused", e.Limit)
}

// maxZipRatio caps a save zip's stated unpacked size at this many times its
// own size (SPEC 14.6).
const maxZipRatio = 50

// CheckSaveZip refuses the save zip name inside root when it is not a zip,
// holds an entry name that would leave its folder, or states an unpacked
// size over maxZipRatio times its own. It reads only the zip's directory,
// never unpacking it (SPEC 14.5, 14.6). AddSave and ImportSave run it
// themselves; a caller may run it earlier to refuse sooner.
func CheckSaveZip(root *os.Root, name string) error {
	return checkZip(root, name, 0)
}

// checkZip is CheckSaveZip with the unpacked limit maxUnpacked, or
// maxZipRatio times the file's size when it is 0.
func checkZip(root *os.Root, name string, maxUnpacked uint64) error {
	f, info, err := openRegular(root, name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if maxUnpacked == 0 {
		maxUnpacked = maxZipRatio * uint64(info.Size()) //nolint:gosec // a file size is never negative
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return ErrNotZip
	}
	var total uint64
	for _, e := range zr.File {
		if !filepath.IsLocal(e.Name) {
			return ErrUnsafeEntry
		}
		total += e.UncompressedSize64
		if total > maxUnpacked || total < e.UncompressedSize64 {
			return UnpackLimitError{Limit: maxUnpacked}
		}
	}
	return nil
}
