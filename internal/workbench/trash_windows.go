package workbench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"media-vault/catalog"
)

// Each name is one component relative to a live directory handle. Deny
// delete sharing on the ancestry, and reject all reparse points (including
// mount points and cloud placeholders), not only Go's ModeSymlink.
type pinnedMove struct {
	dirs                 []windows.Handle
	file                 *os.File
	target               windows.Handle
	leaf                 string
	disposed             bool
	readOnly, posterOnly bool
}

func (p *pinnedMove) close() {
	if p.file != nil {
		p.file.Close()
	}
	for i := len(p.dirs) - 1; i >= 0; i-- {
		windows.CloseHandle(p.dirs[i])
	}
}

func openChild(parent windows.Handle, part string, directory, create, exclusive, readOnly bool) (windows.Handle, windows.ByHandleFileInformation, error) {
	var info windows.ByHandleFileInformation
	if part == "" || strings.ContainsAny(part, "\\/:") || strings.TrimRight(part, ". ") != part || !filepath.IsLocal(part) {
		return 0, info, os.ErrInvalid
	}
	name, err := windows.NewNTUnicodeString(part)
	if err != nil {
		return 0, info, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: parent, ObjectName: name, Attributes: windows.OBJ_DONT_REPARSE | windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	access := uint32(windows.FILE_GENERIC_READ | windows.DELETE)
	if readOnly {
		access = windows.FILE_GENERIC_READ
	}
	share := uint32(windows.FILE_SHARE_READ)
	if exclusive {
		share = 0
	}
	mode, kind := uint32(windows.FILE_OPEN), uint32(windows.FILE_NON_DIRECTORY_FILE)
	if directory {
		access = windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
		share |= windows.FILE_SHARE_WRITE
		kind = windows.FILE_DIRECTORY_FILE
		if create {
			mode = windows.FILE_OPEN_IF
		}
	}
	var h windows.Handle
	var ios windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&h, access, &oa, &ios, nil, 0, share, mode,
		kind|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return 0, info, err
	}
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		!directory && (info.NumberOfLinks != 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0) {
		windows.CloseHandle(h)
		return 0, info, os.ErrInvalid
	}
	return h, info, nil
}

func (p *pinnedMove) directory(parent windows.Handle, part string, create bool) (windows.Handle, error) {
	h, _, err := openChild(parent, part, true, create, false, false)
	if err == nil {
		p.dirs = append(p.dirs, h)
	}
	return h, err
}

// Reject aliases (including 8.3 and substituted drives) and a different
// case-sensitive child. The root comes from the desktop configuration,
// child spelling comes from the actual inventory.
func checkPinnedPath(h windows.Handle, root, rel string) error {
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return os.ErrInvalid
	}
	actual := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\")
	actualRoot, ok := strings.CutSuffix(actual, rel)
	if !ok || !strings.EqualFold(strings.TrimSuffix(actualRoot, "\\"), strings.TrimSuffix(root, "\\")) {
		return os.ErrInvalid
	}
	return nil
}

func (p *pinnedMove) pin(ctx context.Context, root string, t *catalog.TrashEntry, fromTrash, forMove bool) error {
	if !validPath(root) || !validTrashPath(t.Path) || !validTrashID(t.ID) {
		return os.ErrInvalid
	}
	volume := filepath.VolumeName(root) + "\\"
	drive, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return err
	}
	switch windows.GetDriveType(drive) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return os.ErrInvalid
	}
	base, err := windows.CreateFile(drive, windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	p.dirs = append(p.dirs, base)
	// FAT/exFAT may change a file's ID when crossing directories. A move
	// must never succeed on a volume where undo could reject that same file.
	var fsName [32]uint16
	if err := windows.GetVolumeInformationByHandle(base, nil, 0, nil, nil, nil, &fsName[0], uint32(len(fsName))); err != nil ||
		windows.UTF16ToString(fsName[:]) != "NTFS" {
		return errMoveVolume
	}
	if root != volume {
		for part := range strings.SplitSeq(strings.TrimPrefix(root, volume), "\\") {
			base, err = p.directory(base, part, false)
			if err != nil {
				return err
			}
		}
	}
	if err := checkPinnedPath(base, root, ""); err != nil {
		return err
	}
	parent := base
	parts := strings.Split(t.Path, "/")
	// A pending delete is recoverable from the payload alone, even if the
	// now empty original directory has disappeared during downtime.
	if !fromTrash || forMove {
		for _, part := range parts[:len(parts)-1] {
			parent, err = p.directory(parent, part, false)
			if fromTrash && (err == windows.STATUS_OBJECT_NAME_NOT_FOUND || err == windows.STATUS_OBJECT_PATH_NOT_FOUND) {
				return errRestoreParent
			}
			if err != nil {
				return err
			}
		}
		if parent != base {
			if err := checkPinnedPath(parent, root, strings.Join(parts[:len(parts)-1], "\\")); err != nil {
				return err
			}
		}
	}
	leaf := parts[len(parts)-1]
	stored := t.ID + ".mvtrash"
	src, name := parent, leaf
	p.target, p.leaf = parent, leaf
	if fromTrash {
		src, err = p.directory(base, trashDir, false)
		if err != nil {
			return err
		}
		name = stored
	}
	erasing := t.State == "erase" || t.State == "purge"
	if erasing {
		// Missing is evidence only at the final component of the same
		// pinned parent. An unavailable drive is never proof of deletion.
		if fromTrash {
			if err := checkPinnedPath(src, root, trashDir); err != nil {
				return err
			}
		}
		var parentInfo windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(src, &parentInfo); err != nil {
			return err
		}
		parentID := fileIdentity(parentInfo)
		if t.Parent != "" && t.Parent != parentID {
			return catalog.ErrReplaced
		}
		t.Parent = parentID
		p.target, p.leaf = src, name
	}
	h, info, err := openChild(src, name, false, false, erasing, p.readOnly)
	if erasing && err == windows.STATUS_OBJECT_NAME_NOT_FOUND {
		return errVerifiedMissing
	}
	if err != nil {
		return err
	}
	p.file = os.NewFile(uintptr(h), name)
	rel := filepath.FromSlash(t.Path)
	if fromTrash {
		rel = filepath.Join(trashDir, stored)
	}
	if err := checkPinnedPath(h, root, rel); err != nil {
		return err
	}
	identity := fileIdentity(info)
	if t.Identity != "" && identity != t.Identity {
		return catalog.ErrReplaced
	}
	t.Identity = identity
	stat, err := p.file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != t.Size || stat.ModTime().UnixNano() != t.MTimeNS {
		return catalog.ErrReplaced
	}
	// A poster uses only the content-addressed cache. Never stream
	// payload bytes without checking the full digest below.
	if p.readOnly && p.posterOnly {
		return nil
	}
	sum := sha256.New()
	buf := make([]byte, 256<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := p.file.Read(buf)
		sum.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if hex.EncodeToString(sum.Sum(nil)) != t.SHA256 {
		return catalog.ErrReplaced
	}
	if !fromTrash && forMove {
		p.target, err = p.directory(base, trashDir, true)
		if err == nil {
			err = checkPinnedPath(p.target, root, trashDir)
		}
		p.leaf = stored
	}
	return err
}

func fileIdentity(info windows.ByHandleFileInformation) string {
	return fmt.Sprintf("%08x-%08x%08x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
}

// Set disposition on the exclusive handle we hashed. After closing, verify
// that the name is gone relative to the still-pinned parent. Never retry by
// pathname, even if a new occupant has appeared.
func (p *pinnedMove) erase() error {
	var info windows.ByHandleFileInformation
	h := windows.Handle(p.file.Fd())
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_READONLY) != 0 {
		return catalog.ErrReplaced
	}
	disposition := byte(1)
	if err := windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &disposition, 1); err != nil {
		return err
	}
	p.disposed = true
	err := p.file.Close()
	p.file = nil
	if err != nil {
		return err
	}
	other, _, err := openChild(p.target, p.leaf, false, false, false, false)
	if err == windows.STATUS_OBJECT_NAME_NOT_FOUND {
		return nil
	}
	if err == nil {
		windows.CloseHandle(other)
	}
	return errMovePending
}

// FILE_RENAME_INFORMATION with ReplaceIfExists=FALSE. Neither endpoint
// is re-resolved using an absolute pathname after verification.
func (p *pinnedMove) rename() error {
	type renameInfo struct {
		flags  uint32
		dir    windows.Handle
		length uint32
		name   [256]uint16
	}
	dest, err := windows.UTF16FromString(p.leaf)
	if err != nil || len(dest) > 256 {
		return os.ErrInvalid
	}
	info := renameInfo{dir: p.target, length: uint32(len(dest)-1) * 2}
	copy(info.name[:], dest)
	var ios windows.IO_STATUS_BLOCK
	err = windows.NtSetInformationFile(windows.Handle(p.file.Fd()), &ios, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Offsetof(info.name))+info.length, windows.FileRenameInformation)
	if err == windows.STATUS_OBJECT_NAME_COLLISION {
		return os.ErrExist
	}
	return err
}
