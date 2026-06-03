// Package refs loads the packed binary reference file (refs.bin) via mmap.
// The file layout (little-endian):
//
//	[0]    uint32 magic = 0x52494E48 ("RINH")
//	[4]    uint32 count
//	[8..]  float32 vectors[count*14]   (row-major)
//	[end]  uint8   labels[count]
package refs

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const magic uint32 = 0x52494E48

// Refs holds mmap'd views of refs.bin.
type Refs struct {
	data   []byte   // the raw mmap'd bytes (kept to Munmap later)
	Vecs   []float32
	Labels []uint8
	Count  int
}

// Load opens path, validates the header, and returns mmap'd Refs.
// The mmap is PROT_READ | MAP_SHARED so the kernel shares physical pages
// across processes that map the same file.
func Load(path string) (*Refs, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("refs: open %s: %w", path, err)
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("refs: stat: %w", err)
	}
	size := fi.Size()
	if size < 8 {
		return nil, fmt.Errorf("refs: file too small (%d bytes)", size)
	}

	data, err := syscall.Mmap(int(f.Fd()), 0, int(size),
		syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("refs: mmap: %w", err)
	}

	// Validate header.
	mgc := binary.LittleEndian.Uint32(data[0:4])
	if mgc != magic {
		_ = syscall.Munmap(data)
		return nil, fmt.Errorf("refs: bad magic 0x%08X (expected 0x%08X)", mgc, magic)
	}
	count := int(binary.LittleEndian.Uint32(data[4:8]))
	if count == 0 {
		_ = syscall.Munmap(data)
		return nil, fmt.Errorf("refs: count is 0")
	}

	vecBytes := count * 14 * 4
	labelOffset := 8 + vecBytes
	expectedSize := int64(labelOffset + count)
	if size < expectedSize {
		_ = syscall.Munmap(data)
		return nil, fmt.Errorf("refs: file size %d < expected %d", size, expectedSize)
	}

	// Cast vector region to []float32 without copying.
	vecSlice := unsafe.Slice((*float32)(unsafe.Pointer(&data[8])), count*14)
	labelSlice := data[labelOffset : labelOffset+count]

	return &Refs{
		data:   data,
		Vecs:   vecSlice,
		Labels: labelSlice,
		Count:  count,
	}, nil
}

// Close releases the mmap.
func (r *Refs) Close() error {
	return syscall.Munmap(r.data)
}
