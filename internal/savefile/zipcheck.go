package savefile

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
)

// ErrZipTooBig is a save whose zip directory holds more entries or more
// header bytes than Foreman reads. It matches ErrNotZip, so every caller
// that reports an unreadable save reports this one too.
var ErrZipTooBig error = zipTooBigError{}

type zipTooBigError struct{}

func (zipTooBigError) Error() string {
	return "the save's zip holds more files than Foreman reads"
}

func (zipTooBigError) Is(target error) bool { return target == ErrNotZip }

// Limits on a save's zip directory (SPEC 14.6). zip.NewReader keeps every
// entry with its name, extra field and comment, so both the count and the
// bytes are bounded. A real save holds a few thousand short names.
const (
	MaxZipEntries  = 100_000
	MaxZipDirBytes = 16 << 20
)

// Zip record signatures and sizes (PKWARE APPNOTE 4.3).
const (
	zipDirHeaderSig = 0x02014b50
	zipDirHeaderLen = 46
	zipEndSig       = 0x06054b50
	zipEndLen       = 22
	zip64LocatorSig = 0x07064b50
	zip64LocatorLen = 20
	zip64EndSig     = 0x06064b50
	zip64EndLen     = 56
)

// CheckZipDir returns ErrZipTooBig when the zip in r, size bytes long, has
// a central directory over MaxZipEntries entries or MaxZipDirBytes bytes.
// Call it on the open file before zip.NewReader, which builds every entry
// before anyone can count them.
func CheckZipDir(r io.ReaderAt, size int64) error {
	if DirOver(r, size, MaxZipEntries, MaxZipDirBytes) {
		return ErrZipTooBig
	}
	return nil
}

// DirOver reports whether a zip's central directory holds more than
// maxEntries entries or more than maxBytes bytes of headers, reading only
// the headers. zip.NewReader reads headers until one is bad, whatever count
// the end record gives, so the end record is found and the directory start
// worked out by the same steps as readDirectoryEnd in Go's archive/zip, and
// headers are counted from every place it may start reading, so the count
// is never below its own. A zip it would refuse before reading headers is
// not over.
func DirOver(r io.ReaderAt, size int64, maxEntries int, maxBytes int64) bool {
	rec, endAt, ok := zipEndRecord(r, size)
	if !ok {
		return false
	}
	entries := uint64(binary.LittleEndian.Uint16(rec[10:]))
	dirSize := uint64(binary.LittleEndian.Uint32(rec[12:]))
	dirOffset := uint64(binary.LittleEndian.Uint32(rec[16:]))
	if entries == 0xffff || dirSize == 0xffffffff || dirOffset == 0xffffffff {
		at, found, ok := zip64Locator(r, endAt)
		if !ok {
			return false
		}
		if found {
			if entries, dirSize, dirOffset, ok = zip64End(r, at); !ok {
				return false
			}
			endAt = at
		}
	}
	if entries > uint64(maxEntries) { //nolint:gosec // a small positive limit
		return true
	}
	if dirSize > math.MaxInt64 || dirOffset > math.MaxInt64 {
		return false
	}
	// archive/zip starts at base+offset, which is endAt-dirSize, and falls
	// back to the offset alone when base is positive and a header is there.
	off := int64(dirOffset)              //nolint:gosec // checked above
	base := endAt - int64(dirSize) - off //nolint:gosec // checked above
	start := base + off
	if start < 0 || start >= size {
		return false
	}
	if dirOverFrom(r, size, start, maxEntries, maxBytes) {
		return true
	}
	return base > 0 && dirOverFrom(r, size, off, maxEntries, maxBytes)
}

// dirOverFrom reads central directory headers from at, as archive/zip
// reads them, and reports whether their count or bytes pass the limits.
func dirOverFrom(r io.ReaderAt, size, at int64, maxEntries int, maxBytes int64) bool {
	if at < 0 || at >= size {
		return false
	}
	br := bufio.NewReader(io.NewSectionReader(r, at, size-at))
	var head [zipDirHeaderLen]byte
	n, total := 0, int64(0)
	for {
		if _, err := io.ReadFull(br, head[:]); err != nil || binary.LittleEndian.Uint32(head[:]) != zipDirHeaderSig {
			return false
		}
		skip := int64(binary.LittleEndian.Uint16(head[28:])) + int64(binary.LittleEndian.Uint16(head[30:])) + int64(binary.LittleEndian.Uint16(head[32:]))
		n++
		total += zipDirHeaderLen + skip
		if n > maxEntries || total > maxBytes {
			return true
		}
		if _, err := br.Discard(int(skip)); err != nil {
			// archive/zip refuses a header cut short, so it keeps nothing
			// past what was counted.
			return false
		}
	}
}

// zipEndRecord finds the end of central directory record as archive/zip
// does: the last signature in the final 1 KiB, else in the final 65 KiB,
// whose comment fits; a signature whose comment does not fit ends that
// search. It returns the record and where it starts.
func zipEndRecord(r io.ReaderAt, size int64) (rec []byte, at int64, ok bool) {
	for _, n := range []int64{1024, 65 * 1024} {
		n = min(n, size)
		buf := make([]byte, n)
		if _, err := r.ReadAt(buf, size-n); err != nil && err != io.EOF {
			return nil, 0, false
		}
		if p := zipEndInBlock(buf); p >= 0 {
			return buf[p:], size - n + int64(p), true
		}
		if n == size {
			break
		}
	}
	return nil, 0, false
}

// zipEndInBlock is archive/zip's findSignatureInBlock.
func zipEndInBlock(b []byte) int {
	for i := len(b) - zipEndLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(b[i:]) == zipEndSig {
			if i+zipEndLen+int(binary.LittleEndian.Uint16(b[i+20:])) > len(b) {
				return -1
			}
			return i
		}
	}
	return -1
}

// zip64Locator reads the zip64 locator just before the end record at endAt,
// as archive/zip's findDirectory64End does. found is false when there is no
// valid locator; ok is false when archive/zip would refuse the zip.
func zip64Locator(r io.ReaderAt, endAt int64) (at int64, found, ok bool) {
	if endAt < zip64LocatorLen {
		return 0, false, true
	}
	loc := make([]byte, zip64LocatorLen)
	if _, err := r.ReadAt(loc, endAt-zip64LocatorLen); err != nil {
		return 0, false, false
	}
	if binary.LittleEndian.Uint32(loc) != zip64LocatorSig ||
		binary.LittleEndian.Uint32(loc[4:]) != 0 || binary.LittleEndian.Uint32(loc[16:]) != 1 {
		return 0, false, true
	}
	at = int64(binary.LittleEndian.Uint64(loc[8:])) //nolint:gosec // archive/zip converts the same way
	return at, at >= 0, true
}

// zip64End reads the zip64 end record at at: its entry count, directory
// size and offset.
func zip64End(r io.ReaderAt, at int64) (entries, dirSize, dirOffset uint64, ok bool) {
	rec := make([]byte, zip64EndLen)
	if _, err := r.ReadAt(rec, at); err != nil || binary.LittleEndian.Uint32(rec) != zip64EndSig {
		return 0, 0, 0, false
	}
	return binary.LittleEndian.Uint64(rec[32:]), binary.LittleEndian.Uint64(rec[40:]), binary.LittleEndian.Uint64(rec[48:]), true
}
