// SPDX-License-Identifier: Apache-2.0

// Package mbox stores mail in the classic Unix mbox format (mboxrd variant:
// "From " lines in message text are quoted with ">" reversibly). Messages are
// written with LF line endings; use ToCRLF when handing one to a protocol.
package mbox

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Location is the byte range of one message payload inside an mbox file. It
// excludes the "From " separator line and the blank line after the message,
// and covers the bytes as stored (quoted).
type Location struct {
	Offset int64
	Length int64
}

type Header struct{ Name, Value string }

type Entry struct {
	Message  []byte // RFC 822 text, CRLF or LF
	Received time.Time
	Headers  []Header // prepended to the message header block
}

var fromPrefix = []byte("From ")

var locks sync.Map // path -> *sync.Mutex

func lockFor(path string) *sync.Mutex {
	m, _ := locks.LoadOrStore(path, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func quote(b []byte) []byte {
	var out bytes.Buffer
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		if hasFromAfterGt(line) {
			out.WriteByte('>')
		}
		out.Write(line)
	}
	return out.Bytes()
}

func hasFromAfterGt(line []byte) bool {
	i := 0
	for i < len(line) && line[i] == '>' {
		i++
	}
	return bytes.HasPrefix(line[i:], fromPrefix)
}

func unquote(b []byte) []byte {
	var out bytes.Buffer
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		if len(line) > 0 && line[0] == '>' && hasFromAfterGt(line) {
			line = line[1:]
		}
		out.Write(line)
	}
	return out.Bytes()
}

// ToCRLF converts LF line endings to CRLF.
func ToCRLF(b []byte) []byte {
	return bytes.ReplaceAll(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
}

func payload(e Entry) []byte {
	msg := bytes.ReplaceAll(e.Message, []byte("\r\n"), []byte("\n"))
	if len(msg) > 0 && msg[len(msg)-1] != '\n' {
		msg = append(msg, '\n')
	}
	var hdr bytes.Buffer
	for _, h := range e.Headers {
		fmt.Fprintf(&hdr, "%s: %s\n", h.Name, h.Value)
	}
	return quote(append(hdr.Bytes(), msg...))
}

// Append writes the entries to the end of the mbox file (created with mode
// 0600 and its folder with 0700), fsyncs once, and returns each message's
// location.
func Append(path string, entries []Entry) ([]Location, error) {
	mu := lockFor(path)
	mu.Lock()
	defer mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if size > 0 {
		tail := make([]byte, 2)
		n := int64(len(tail))
		if size < n {
			n = size
		}
		if _, err := f.ReadAt(tail[:n], size-n); err != nil {
			return nil, err
		}
		switch {
		case tail[n-1] != '\n':
			buf.WriteString("\n\n")
		case n < 2 || tail[n-2] != '\n':
			buf.WriteString("\n")
		}
	}

	locs := make([]Location, 0, len(entries))
	for _, e := range entries {
		ts := e.Received
		if ts.IsZero() {
			ts = time.Now()
		}
		fmt.Fprintf(&buf, "From lumanet@localhost %s\n", ts.UTC().Format("Mon Jan _2 15:04:05 2006"))
		p := payload(e)
		locs = append(locs, Location{Offset: size + int64(buf.Len()), Length: int64(len(p))})
		buf.Write(p)
		buf.WriteByte('\n')
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	return locs, nil
}

// Read returns the message at loc with quoting removed (LF line endings).
func Read(path string, loc Location) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw := make([]byte, loc.Length)
	if _, err := f.ReadAt(raw, loc.Offset); err != nil {
		return nil, fmt.Errorf("read %s at %d+%d: %w", path, loc.Offset, loc.Length, err)
	}
	return unquote(raw), nil
}

// Scan walks every message in the file in order. A missing file is an empty
// mbox. It uses only the file, so an index can always be rebuilt from it.
func Scan(path string, fn func(loc Location, msg []byte) error) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 1<<20)
	var (
		pos      int64
		cur      bytes.Buffer
		curStart int64
		inMsg    bool
	)
	flush := func() error {
		if !inMsg {
			return nil
		}
		b := cur.Bytes()
		if bytes.HasSuffix(b, []byte("\n\n")) {
			b = b[:len(b)-1]
		}
		return fn(Location{Offset: curStart, Length: int64(len(b))}, unquote(b))
	}
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if bytes.HasPrefix(line, fromPrefix) {
				if err := flush(); err != nil {
					return err
				}
				cur.Reset()
				curStart = pos + int64(len(line))
				inMsg = true
			} else if inMsg {
				cur.Write(line)
			}
			pos += int64(len(line))
		}
		if err == io.EOF {
			return flush()
		}
		if err != nil {
			return err
		}
	}
}
