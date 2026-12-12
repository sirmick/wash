package washmount

import (
	"bytes"
	"context"
	"errors"
	"hash/fnv"
	"io"
	"os"
	"path"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/pkg/sftp"
	"golang.org/x/sys/unix"
)

// sftpNode is one inode in the mounted tree. Its remote path is derived from its
// live position in the inode tree (see rpath), not stored — so it follows the
// node across renames. Every operation delegates to the SFTP client on the
// shared root, the single seam where a wash-native backend could later slot in.
type sftpNode struct {
	fs.Inode
	root *sftpRoot
}

// rpath is this node's absolute path on the remote, recomputed from its current
// tree position so it remains valid after the node has been renamed/moved.
func (n *sftpNode) rpath() string {
	return path.Join(n.root.base, n.Path(n.Root()))
}

// Interface assertions: this is the set of operations the SFTP backend supports.
var (
	_ fs.NodeGetattrer  = (*sftpNode)(nil)
	_ fs.NodeSetattrer  = (*sftpNode)(nil)
	_ fs.NodeLookuper   = (*sftpNode)(nil)
	_ fs.NodeReaddirer  = (*sftpNode)(nil)
	_ fs.NodeOpener     = (*sftpNode)(nil)
	_ fs.NodeReader     = (*sftpNode)(nil)
	_ fs.NodeWriter     = (*sftpNode)(nil)
	_ fs.NodeFsyncer    = (*sftpNode)(nil)
	_ fs.NodeFlusher    = (*sftpNode)(nil)
	_ fs.NodeReleaser   = (*sftpNode)(nil)
	_ fs.NodeCreater    = (*sftpNode)(nil)
	_ fs.NodeMkdirer    = (*sftpNode)(nil)
	_ fs.NodeRmdirer    = (*sftpNode)(nil)
	_ fs.NodeUnlinker   = (*sftpNode)(nil)
	_ fs.NodeRenamer    = (*sftpNode)(nil)
	_ fs.NodeReadlinker = (*sftpNode)(nil)
	_ fs.NodeSymlinker  = (*sftpNode)(nil)
)

// idFromPath gives a stable inode number per remote path, so repeated Lookups of
// the same path resolve to one inode (the go-fuse inode table dedups on it)
// rather than a fresh node each time.
func idFromPath(p string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(p))
	return h.Sum64()
}

// newChild builds (or reuses) the child inode for a remote path given its stat.
func (n *sftpNode) newChild(ctx context.Context, p string, fi os.FileInfo) *fs.Inode {
	child := &sftpNode{root: n.root}
	stable := fs.StableAttr{
		Mode: modeBits(fi.Mode()) & syscall.S_IFMT,
		Ino:  idFromPath(p),
	}
	return n.NewInode(ctx, child, stable)
}

func (n *sftpNode) Getattr(ctx context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(n.rpath())
		return
	}); errno != 0 {
		return errno
	}
	n.root.fillAttr(fi, &out.Attr)
	return 0
}

func (n *sftpNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p := path.Join(n.rpath(), name)
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(p)
		return
	}); errno != 0 {
		return nil, errno
	}
	n.root.fillAttr(fi, &out.Attr)
	// Keep inode identity across a rename. The inode number is hashed from
	// the PATH, but a renamed node keeps its old number while sitting at the
	// new name in the tree (go-fuse's Rename moves it). Minting a fresh inode
	// from the new path here would make go-fuse replace the child and orphan
	// the renamed node: fstat/ftruncate on an fd opened before the rename
	// would then resolve to a "deleted" placeholder, and one file would show
	// two inode numbers. So if the tree already holds a child of this name
	// and type, that IS the file — hand it back.
	if child := n.existingChild(name, fi); child != nil {
		return child, 0
	}
	return n.newChild(ctx, p, fi), 0
}

// existingChild returns the live inode already attached under name when its
// file type matches fi (a same-named path that changed type is a new object).
func (n *sftpNode) existingChild(name string, fi os.FileInfo) *fs.Inode {
	child := n.GetChild(name)
	if child == nil || child.StableAttr().Mode != modeBits(fi.Mode())&syscall.S_IFMT {
		return nil
	}
	return child
}

func (n *sftpNode) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	var infos []os.FileInfo
	if errno := n.root.run(ctx, "readdir", func(cl *sftp.Client) (err error) {
		infos, err = cl.ReadDir(n.rpath())
		return
	}); errno != 0 {
		return nil, errno
	}
	entries := make([]fuse.DirEntry, 0, len(infos))
	for _, fi := range infos {
		ino := idFromPath(path.Join(n.rpath(), fi.Name()))
		if child := n.existingChild(fi.Name(), fi); child != nil {
			ino = child.StableAttr().Ino // a renamed node keeps its number
		}
		entries = append(entries, fuse.DirEntry{
			Name: fi.Name(),
			Mode: modeBits(fi.Mode()) & syscall.S_IFMT,
			Ino:  ino,
		})
	}
	return fs.NewListDirStream(entries), 0
}

func (n *sftpNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	var h *fileHandle
	if errno := n.root.run(ctx, "open", func(cl *sftp.Client) error {
		f, err := cl.OpenFile(n.rpath(), int(flags))
		if err != nil {
			return err
		}
		h = &fileHandle{f: f, owner: cl, flags: reopenFlags(int(flags))}
		return nil
	}); errno != 0 {
		return nil, 0, errno
	}
	return h, 0, 0
}

func (n *sftpNode) Read(ctx context.Context, f fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	h := f.(*fileHandle)
	// Read into a PRIVATE buffer, never go-fuse's `dest`. On an op timeout
	// run() abandons the goroutine while ReadAt is still in flight; if that
	// goroutine were writing into `dest` (go-fuse pool memory), go-fuse would
	// recycle the slice to an unrelated request and the late write would
	// scribble remote bytes into someone else's buffer — cross-request memory
	// corruption (TODO-sftp-mount-bugs.md Critical). A private buffer the
	// abandoned goroutine alone retains is harmless to over-write.
	buf := make([]byte, len(dest))
	var num int
	if errno := n.root.run(ctx, "read", func(cl *sftp.Client) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		f, err := h.get(cl, n.rpath())
		if err != nil {
			return err
		}
		nn, err := f.ReadAt(buf, off)
		num = nn
		// EOF is success, not an error — including a zero-byte read at/after
		// EOF (POSIX returns 0). pkg/sftp returns the bare io.EOF sentinel
		// (not *sftp.StatusError), which toErrno would otherwise default to
		// EIO, turning a clean end-of-file into an I/O error
		// (TODO-sftp-mount-bugs.md). errors.Is covers num>0 and num==0 alike.
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}); errno != 0 {
		return nil, errno
	}
	// run() returned 0 only after the goroutine finished (channel happens-
	// before), so buf[:num] is fully written and safe to hand back.
	return fuse.ReadResultData(buf[:num]), 0
}

func (n *sftpNode) Write(ctx context.Context, f fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	h := f.(*fileHandle)
	// As with Read, a timed-out worker can outlive go-fuse's buffer.
	// Snapshot the bytes before starting it, even if it waits for h.mu.
	data = bytes.Clone(data)
	var num int
	if errno := n.root.run(ctx, "write", func(cl *sftp.Client) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		f, err := h.get(cl, n.rpath())
		if err != nil {
			return err
		}
		num, err = f.WriteAt(data, off)
		return err
	}); errno != 0 {
		return 0, errno
	}
	return uint32(num), 0
}

func (n *sftpNode) Fsync(ctx context.Context, f fs.FileHandle, _ uint32) syscall.Errno {
	h := f.(*fileHandle)
	// Request real server-side durability via fsync@openssh.com ((*File).Sync).
	// A no-op fsync only guarantees the bytes were transmitted, not persisted —
	// a weakening atomic-save editors rely on (TODO-sftp-mount-bugs.md Low).
	errno := n.root.run(ctx, "fsync", func(cl *sftp.Client) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		f, err := h.get(cl, n.rpath())
		if err != nil {
			return err
		}
		return f.Sync()
	})
	// A server without the extension answers OP_UNSUPPORTED → ENOSYS; degrade
	// to success (data is already sent) rather than failing fsync(2), which
	// some apps treat as fatal.
	if errno == syscall.ENOSYS {
		return 0
	}
	return errno
}

func (n *sftpNode) Flush(ctx context.Context, f fs.FileHandle) syscall.Errno {
	return 0
}

func (n *sftpNode) Release(ctx context.Context, f fs.FileHandle) syscall.Errno {
	h := f.(*fileHandle)
	return n.root.run(ctx, "close", func(cl *sftp.Client) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.owner != cl {
			// Opened on a connection that has since died: the server-side
			// handle went with it, and a Close on the dead client would only
			// report connection-lost (and poison cl via markDead).
			return nil
		}
		return h.f.Close()
	})
}

func (n *sftpNode) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	p := path.Join(n.rpath(), name)
	var f *sftp.File
	var h *fileHandle
	if errno := n.root.run(ctx, "create", func(cl *sftp.Client) (err error) {
		f, err = cl.OpenFile(p, int(flags)|os.O_CREATE)
		if err == nil {
			h = &fileHandle{f: f, owner: cl, flags: reopenFlags(int(flags))}
		}
		return
	}); errno != 0 {
		return nil, nil, 0, errno
	}
	// SFTP OpenFile carries no mode, so set permissions after creation. If a
	// post-create step fails, roll the new file back — otherwise Create returns
	// an error to the app yet leaves a zero-byte default-mode file behind
	// (TODO-sftp-mount-bugs.md Low). FUSE Create is new-file semantics (the
	// kernel does a Lookup first), so removing p is safe.
	rollback := func() {
		f.Close()
		n.root.run(ctx, "create-rollback", func(cl *sftp.Client) error { return cl.Remove(p) })
	}
	if errno := n.root.run(ctx, "chmod", func(cl *sftp.Client) error {
		return cl.Chmod(p, os.FileMode(mode)&os.ModePerm)
	}); errno != 0 {
		rollback()
		return nil, nil, 0, errno
	}
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(p)
		return
	}); errno != 0 {
		rollback()
		return nil, nil, 0, errno
	}
	n.root.fillAttr(fi, &out.Attr)
	return n.newChild(ctx, p, fi), h, 0, 0
}

func (n *sftpNode) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p := path.Join(n.rpath(), name)
	if errno := n.root.run(ctx, "mkdir", func(cl *sftp.Client) error {
		return cl.Mkdir(p)
	}); errno != 0 {
		return nil, errno
	}
	// Best-effort mode; mkdir in SFTP does not take one.
	n.root.run(ctx, "chmod", func(cl *sftp.Client) error { return cl.Chmod(p, os.FileMode(mode)&os.ModePerm) })
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(p)
		return
	}); errno != 0 {
		// Roll the new dir back so a failed Mkdir doesn't leave one behind.
		n.root.run(ctx, "mkdir-rollback", func(cl *sftp.Client) error { return cl.RemoveDirectory(p) })
		return nil, errno
	}
	n.root.fillAttr(fi, &out.Attr)
	return n.newChild(ctx, p, fi), 0
}

func (n *sftpNode) Rmdir(ctx context.Context, name string) syscall.Errno {
	return n.root.run(ctx, "rmdir", func(cl *sftp.Client) error {
		return cl.RemoveDirectory(path.Join(n.rpath(), name))
	})
}

func (n *sftpNode) Unlink(ctx context.Context, name string) syscall.Errno {
	return n.root.run(ctx, "unlink", func(cl *sftp.Client) error {
		return cl.Remove(path.Join(n.rpath(), name))
	})
}

func (n *sftpNode) Rename(ctx context.Context, name string, newParent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	np, ok := newParent.(*sftpNode)
	if !ok {
		return syscall.EXDEV
	}
	// RENAME_EXCHANGE / RENAME_WHITEOUT have no SFTP equivalent. A one-way
	// PosixRename that returned 0 would make the kernel branch into
	// ExchangeChild and swap the dentry tree as if both entries still existed
	// — kernel view diverges from the backing store. Reject rather than lie
	// (TODO-sftp-mount-bugs.md Medium).
	if flags&(unix.RENAME_EXCHANGE|unix.RENAME_WHITEOUT) != 0 {
		return syscall.EINVAL
	}
	from := path.Join(n.rpath(), name)
	to := path.Join(np.rpath(), newName)
	noreplace := flags&unix.RENAME_NOREPLACE != 0
	return n.root.run(ctx, "rename", func(cl *sftp.Client) error {
		if noreplace {
			// The caller demanded the target not be clobbered, but PosixRename
			// always replaces. Refuse if it already exists. (Small TOCTOU vs a
			// concurrent create — the SFTP base protocol has no atomic
			// no-replace rename; a silent overwrite is the worse failure.)
			if _, err := cl.Lstat(to); err == nil {
				return os.ErrExist // → EEXIST
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		// PosixRename atomically replaces the target if the server supports the
		// posix-rename@openssh.com extension; it is the right default for a
		// rename-over-existing.
		err := cl.PosixRename(from, to)
		if isUnsupported(err) {
			// Non-OpenSSH server without the extension answers OP_UNSUPPORTED →
			// every mv would spuriously ENOSYS. Fall back to plain SSH_FXP_RENAME
			// (TODO-sftp-mount-bugs.md Low). NOREPLACE is already enforced above;
			// plain rename's clobber semantics vary by server, accepted for this
			// rare path.
			return cl.Rename(from, to)
		}
		return err
	})
}

// isUnsupported reports whether err is the SFTP OP_UNSUPPORTED status (a
// server that lacks the requested protocol extension).
func isUnsupported(err error) bool {
	var se *sftp.StatusError
	return errors.As(err, &se) && se.Code == uint32(sftp.ErrSshFxOpUnsupported)
}

func (n *sftpNode) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if sz, ok := in.GetSize(); ok {
		if errno := n.root.run(ctx, "truncate", func(cl *sftp.Client) error {
			return cl.Truncate(n.rpath(), int64(sz))
		}); errno != 0 {
			return errno
		}
	}
	if mode, ok := in.GetMode(); ok {
		if errno := n.root.run(ctx, "chmod", func(cl *sftp.Client) error {
			return cl.Chmod(n.rpath(), os.FileMode(mode)&os.ModePerm)
		}); errno != 0 {
			return errno
		}
	}
	atime, aok := in.GetATime()
	mtime, mok := in.GetMTime()
	if aok || mok {
		if !aok {
			atime = time.Now()
		}
		if !mok {
			mtime = time.Now()
		}
		if errno := n.root.run(ctx, "chtimes", func(cl *sftp.Client) error {
			return cl.Chtimes(n.rpath(), atime, mtime)
		}); errno != 0 {
			return errno
		}
	}
	// Report the post-change state.
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(n.rpath())
		return
	}); errno != 0 {
		return errno
	}
	n.root.fillAttr(fi, &out.Attr)
	return 0
}

func (n *sftpNode) Readlink(ctx context.Context) ([]byte, syscall.Errno) {
	var target string
	if errno := n.root.run(ctx, "readlink", func(cl *sftp.Client) (err error) {
		target, err = cl.ReadLink(n.rpath())
		return
	}); errno != 0 {
		return nil, errno
	}
	return []byte(target), 0
}

func (n *sftpNode) Symlink(ctx context.Context, target, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	p := path.Join(n.rpath(), name)
	if errno := n.root.run(ctx, "symlink", func(cl *sftp.Client) error {
		return cl.Symlink(target, p)
	}); errno != 0 {
		return nil, errno
	}
	var fi os.FileInfo
	if errno := n.root.run(ctx, "lstat", func(cl *sftp.Client) (err error) {
		fi, err = cl.Lstat(p)
		return
	}); errno != 0 {
		return nil, errno
	}
	n.root.fillAttr(fi, &out.Attr)
	return n.newChild(ctx, p, fi), 0
}
