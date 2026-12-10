// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveIntoNeverOverwrites(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads") // does not exist yet
	a, err := saveInto(dir, "report.pdf", []byte("one"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := saveInto(dir, "report.pdf", []byte("two"))
	c, _ := saveInto(dir, "noext", []byte("x"))
	d, _ := saveInto(dir, "noext", []byte("y"))
	if filepath.Base(a) != "report.pdf" || filepath.Base(b) != "report (2).pdf" || filepath.Base(c) != "noext" || filepath.Base(d) != "noext (2)" {
		t.Fatalf("names: %s %s %s %s", a, b, c, d)
	}
	if got, _ := os.ReadFile(a); string(got) != "one" {
		t.Errorf("first file was overwritten: %q", got)
	}
	if got, _ := os.ReadFile(b); string(got) != "two" {
		t.Errorf("second file: %q", got)
	}
}

func TestRiskyTypesAreNeverOpened(t *testing.T) {
	for _, n := range []string{"setup.exe", "a.BAT", "x.ps1", "run.sh", "invoice.docm", "evil.lnk", "page.js"} {
		if !riskyExt[strings.ToLower(filepath.Ext(n))] {
			t.Errorf("%s must be refused", n)
		}
	}
	for _, n := range []string{"report.pdf", "photo.jpg", "notes.txt", "sheet.xlsx", "memo.docx"} {
		if riskyExt[strings.ToLower(filepath.Ext(n))] {
			t.Errorf("%s must be openable", n)
		}
	}
}

func TestAttachmentSaveAndOpenEndpoints(t *testing.T) {
	h := newHarness(t)
	h.login()
	dir := t.TempDir()
	var opened []string
	h.srv.downloadDir = func() string { return dir }
	h.srv.openFile = func(p string) error { opened = append(opened, p); return nil }

	var hits struct{ Messages []struct{ ID int64 } }
	h.get("/api/messages?q=agenda", &hits)
	if len(hits.Messages) == 0 {
		t.Fatal("demo message with an attachment not found")
	}
	base := "/api/messages/" + itoa(int(hits.Messages[0].ID)) + "/attachments/0"

	var saved struct{ Path, Name, Folder string }
	if code := h.postJSON(base+"/save", "{}", &saved); code != 200 || filepath.Dir(saved.Path) != dir || saved.Folder != dir {
		t.Fatalf("save: %d %+v", code, saved)
	}
	if st, err := os.Stat(saved.Path); err != nil || st.Size() < 100 {
		t.Fatalf("saved file: %v %v", st, err)
	}
	var again struct{ Name string }
	h.postJSON(base+"/save", "{}", &again)
	if again.Name == saved.Name {
		t.Errorf("second save overwrote or reused %q", again.Name)
	}

	var op struct{ Path string }
	if code := h.postJSON(base+"/open", "{}", &op); code != 200 || len(opened) != 1 || opened[0] != op.Path {
		t.Fatalf("open: %d %+v opened=%v", code, op, opened)
	}
	if !strings.HasSuffix(op.Path, ".pdf") {
		t.Errorf("opened file lost its type: %s", op.Path)
	}
	if code := h.postJSON("/api/messages/"+itoa(int(hits.Messages[0].ID))+"/attachments/99/save", "{}", nil); code != 404 {
		t.Errorf("missing attachment: %d", code)
	}
}
