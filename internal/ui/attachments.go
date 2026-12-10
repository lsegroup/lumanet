// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// riskyExt are file types that run code or change the system when opened. They can be saved but
// never opened from lumanet: that decision is made in a file manager, on purpose.
var riskyExt = map[string]bool{
	".exe": true, ".bat": true, ".cmd": true, ".com": true, ".scr": true, ".msi": true, ".msp": true, ".ps1": true, ".psm1": true,
	".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true, ".hta": true, ".jar": true, ".lnk": true,
	".reg": true, ".dll": true, ".cpl": true, ".sh": true, ".bash": true, ".run": true, ".bin": true, ".appimage": true,
	".desktop": true, ".command": true, ".app": true, ".pkg": true, ".dmg": true, ".deb": true, ".rpm": true, ".apk": true,
	".iso": true, ".img": true, ".vhd": true, ".docm": true, ".xlsm": true, ".pptm": true, ".chm": true, ".url": true, ".py": true,
}

// downloadsDir is the user's Downloads folder (Linux: XDG_DOWNLOAD_DIR when set).
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if runtime.GOOS == "linux" {
		if f, err := os.Open(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				if v, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "XDG_DOWNLOAD_DIR="); ok {
					v = strings.Trim(strings.ReplaceAll(v, "$HOME", home), `"`)
					if filepath.IsAbs(v) {
						return v
					}
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

// uniquePath returns dir/name, or dir/name (2).ext and so on when that file exists; the file is created empty so
// two saves at the same moment cannot pick the same name. It never overwrites.
func uniquePath(dir, name string) (string, *os.File, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		p := filepath.Join(dir, name)
		if i > 1 {
			p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return p, f, nil
		}
		if !os.IsExist(err) {
			return "", nil, err
		}
	}
	return "", nil, fmt.Errorf("too many files named %q in %s", name, dir)
}

func saveInto(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	p, f, err := uniquePath(dir, name)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(p)
		return "", err
	}
	return p, f.Close()
}

// openWithSystem hands a file to the program the operating system has chosen for its type.
func openWithSystem(path string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", path)
	case "darwin":
		c = exec.Command("open", path)
	default:
		c = exec.Command("xdg-open", path)
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

func (s *Server) attachmentOf(w http.ResponseWriter, r *http.Request) (name string, data []byte, ok bool) {
	id, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err2 := strconv.Atoi(r.PathValue("n"))
	if err1 != nil || err2 != nil || n < 0 {
		fail(w, 400, "bad request")
		return "", nil, false
	}
	raw, err := s.ws.ReadMessage(id)
	if err != nil {
		fail(w, 404, "no such message")
		return "", nil, false
	}
	b, err := RenderMessage(raw)
	if err != nil || n >= len(b.Attachments) {
		fail(w, 404, "no such attachment")
		return "", nil, false
	}
	a := b.Attachments[n]
	return SafeFilename(a.Name), a.Data, true
}

// handleAttachmentSave writes the attachment into the Downloads folder and says where it went.
func (s *Server) handleAttachmentSave(w http.ResponseWriter, r *http.Request) {
	name, data, ok := s.attachmentOf(w, r)
	if !ok {
		return
	}
	dir := downloadsDir()
	if s.downloadDir != nil {
		dir = s.downloadDir()
	}
	p, err := saveInto(dir, name, data)
	if err != nil {
		fail(w, 500, "Could not save the file: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"path": p, "name": filepath.Base(p), "folder": dir})
}

// handleAttachmentOpen saves the attachment to a private temporary folder and opens it with the system's program for
// that type. Programs and scripts are refused; they can be saved instead.
func (s *Server) handleAttachmentOpen(w http.ResponseWriter, r *http.Request) {
	name, data, ok := s.attachmentOf(w, r)
	if !ok {
		return
	}
	if ext := strings.ToLower(filepath.Ext(name)); ext == "" || riskyExt[ext] {
		fail(w, 400, "lumanet does not open this kind of file (it can run code). Save it and open it yourself if you trust it.")
		return
	}
	dir, err := os.MkdirTemp("", "lumanet-open-")
	if err != nil {
		fail(w, 500, err.Error())
		return
	}
	p, err := saveInto(dir, name, data)
	if err != nil {
		fail(w, 500, "Could not prepare the file: "+err.Error())
		return
	}
	open := openWithSystem
	if s.openFile != nil {
		open = s.openFile
	}
	if err := open(p); err != nil {
		fail(w, 500, "No program could open this file: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"path": p})
}
