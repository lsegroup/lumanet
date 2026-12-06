// SPDX-License-Identifier: Apache-2.0

package mbox

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var tricky = [][]byte{
	[]byte("Subject: one\r\n\r\nhello\r\nFrom me to you\r\n>From quoted\r\n>>From double\r\nFrom\r\nend\r\n"),
	[]byte("Subject: two\r\n\r\nno trailing newline"),
	[]byte("Subject: three\r\n\r\nbody ends with blank line\r\n\r\n"),
	[]byte("From: x@y\r\nSubject: four\r\n\r\nFrom the start\r\n"),
}

func lf(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	return b
}

func TestRoundTripAndScanMatchAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "INBOX.mbox")
	hdr := []Header{{"X-Lumanet-UID", "7"}}

	first, err := Append(path, []Entry{{Message: tricky[0], Headers: hdr}, {Message: tricky[1], Headers: hdr}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := Append(path, []Entry{{Message: tricky[2], Headers: hdr}, {Message: tricky[3], Headers: hdr}})
	if err != nil {
		t.Fatal(err)
	}
	locs := append(first, second...)

	for i, loc := range locs {
		got, err := Read(path, loc)
		if err != nil {
			t.Fatal(err)
		}
		want := append([]byte("X-Lumanet-UID: 7\n"), lf(tricky[i])...)
		if !bytes.Equal(got, want) {
			t.Fatalf("message %d read back wrong:\n got  %q\n want %q", i, got, want)
		}
	}

	var scanned []Location
	err = Scan(path, func(loc Location, msg []byte) error {
		scanned = append(scanned, loc)
		want := append([]byte("X-Lumanet-UID: 7\n"), lf(tricky[len(scanned)-1])...)
		if !bytes.Equal(msg, want) {
			t.Errorf("scan message %d wrong:\n got  %q\n want %q", len(scanned)-1, msg, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(scanned) != len(locs) {
		t.Fatalf("scan found %d messages, appended %d", len(scanned), len(locs))
	}
	for i := range locs {
		if scanned[i] != locs[i] {
			t.Fatalf("location %d: scan %+v != append %+v", i, scanned[i], locs[i])
		}
	}
}

func TestAppendToForeignMboxWithoutTrailingBlankLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.mbox")
	if err := os.WriteFile(path, []byte("From a@b Mon Jan  1 00:00:00 2026\nSubject: old\n\nold body\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Append(path, []Entry{{Message: []byte("Subject: new\r\n\r\nnew body\r\n"), Received: time.Unix(0, 0)}}); err != nil {
		t.Fatal(err)
	}
	var subjects []string
	if err := Scan(path, func(_ Location, msg []byte) error {
		subjects = append(subjects, string(bytes.SplitN(msg, []byte("\n"), 2)[0]))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(subjects) != 2 || subjects[0] != "Subject: old" || subjects[1] != "Subject: new" {
		t.Fatalf("got %v", subjects)
	}
}

func TestScanMissingFileIsEmpty(t *testing.T) {
	if err := Scan(filepath.Join(t.TempDir(), "none.mbox"), func(Location, []byte) error { t.Fatal("called"); return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestToCRLF(t *testing.T) {
	if got := string(ToCRLF([]byte("a\nb\r\nc"))); got != "a\r\nb\r\nc" {
		t.Fatalf("got %q", got)
	}
}
