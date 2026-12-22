package history

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/sirmick/wash/codeindex/model"
	"io"
	"os"
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

// ReadBlob uses temporary private byte staging, removed before return. Memory is
// bounded independently of blob size; disk and Git I/O scale with the blob.
func (p *Provider) ReadBlob(ctx context.Context, r model.BlobRequest) (result model.BlobResult, err error) {
	defer func() {
		if err != nil {
			result = model.BlobResult{}
			err = mapped(ctx, err)
		}
	}()
	if err = rootOK(r.Root); err != nil {
		return
	}
	if err = r.Validate(); err != nil {
		return
	}
	if r.MaxBytes == 0 {
		r.MaxBytes = 16384
	}
	var b *batch
	b, err = startBatch(ctx, r.Root)
	if err != nil {
		return
	}
	defer b.close()
	var f *os.File
	f, err = os.CreateTemp("", "codeindex-blob-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	defer f.Close()
	hash := sha256.New()
	var size int64
	err = b.object(r.ObjectID, func(typ string, n int64, src io.Reader) error {
		if typ != "blob" {
			return failure(model.InvalidArgument, "object is not a blob")
		}
		size = n
		if r.StartByte > n {
			return failure(model.InvalidArgument, "offset exceeds blob size")
		}
		written, e := io.Copy(io.MultiWriter(f, hash), contextReader{ctx, src})
		if e == nil && written != n {
			return io.ErrUnexpectedEOF
		}
		return e
	})
	if err != nil {
		return
	}
	start, end := r.StartByte, min(size, r.StartByte+int64(r.MaxBytes))
	truncated := end < size
	if r.StartByte == size {
		start, end = size, size
		truncated = false
	} else if r.ContextLines > 0 {
		if _, err = f.Seek(0, 0); err != nil {
			return
		}
		reader := bufio.NewReader(contextReader{ctx, f})
		previous := []int64{0}
		var lineStart, anchorStart, windowStart, windowEnd int64
		found := false
		remaining := r.ContextLines
		for pos := int64(0); pos < size; pos++ {
			v, e := reader.ReadByte()
			if e != nil {
				err = e
				return
			}
			if pos == r.StartByte {
				found = true
				anchorStart = lineStart
				windowStart = previous[0]
			}
			if v == '\n' {
				if found {
					if remaining == 0 {
						windowEnd = pos + 1
						break
					}
					remaining--
				} else {
					lineStart = pos + 1
					previous = append(previous, lineStart)
					if len(previous) > r.ContextLines+1 {
						previous = previous[1:]
					}
				}
			}
		}
		if windowEnd == 0 {
			windowEnd = size
		}
		start, end = windowStart, windowEnd
		if end-start > int64(r.MaxBytes) {
			start = min(anchorStart, end-int64(r.MaxBytes))
			if end-start > int64(r.MaxBytes) {
				end = start + int64(r.MaxBytes)
			}
		}
		truncated = start > windowStart || end < windowEnd
	}
	if _, err = f.Seek(0, 0); err != nil {
		return
	}
	reader := bufio.NewReader(contextReader{ctx, f})
	pos := model.Position{}
	var span model.Range
	for pos.Byte <= end {
		if pos.Byte == start {
			span.Start = pos
		}
		if pos.Byte == end {
			span.End = pos
			break
		}
		v, e := reader.ReadByte()
		if e != nil {
			err = e
			return
		}
		pos.Byte++
		if v == '\n' {
			pos.Line++
			pos.Column = 0
		} else {
			pos.Column++
		}
	}
	data := make([]byte, int(end-start))
	if _, err = f.ReadAt(data, start); err != nil && !(err == io.EOF && len(data) == 0) {
		return
	}
	err = nil
	result = model.BlobResult{ObjectID: r.ObjectID, Content: model.Digest(hex.EncodeToString(hash.Sum(nil))), Size: size, Bytes: data, Range: span, Truncated: truncated}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return
}
