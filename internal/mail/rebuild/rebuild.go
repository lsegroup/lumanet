// SPDX-License-Identifier: Apache-2.0

// Package rebuild recreates the mail index from the mbox files alone. The
// mbox files are the source of truth; the index is a disposable cache.
package rebuild

import (
	"bytes"
	"fmt"
	"io/fs"
	"mime"
	"net/mail"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lse.group/lumanet/internal/mail/mbox"
	"lse.group/lumanet/internal/mail/mimeutil"
	"lse.group/lumanet/internal/mail/store"
)

type folderInfo struct {
	name        string
	rel         string
	uidValidity uint32
	lastUID     uint32
}

// Account clears the account's index and re-reads every *.mbox under
// emailDir. Messages written by lumanet carry X-Lumanet-* headers that
// identify folder, UID and flags. If a UID occurs twice (an interrupted
// download), the later copy wins.
func Account(st *store.Store, account, emailDir string, logf func(string, ...any)) error {
	if err := st.ResetAccount(account); err != nil {
		return err
	}
	folders := map[string]*folderInfo{}
	total, skipped := 0, 0

	err := filepath.WalkDir(emailDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".mbox") {
			return nil
		}
		rel, err := filepath.Rel(emailDir, path)
		if err != nil {
			return err
		}
		var batch []store.Message
		scanErr := mbox.Scan(path, func(loc mbox.Location, msg []byte) error {
			m, fi, ok := parse(account, msg)
			if !ok {
				skipped++
				return nil
			}
			m.MboxOffset, m.MboxLen = loc.Offset, loc.Length
			fi.rel = filepath.ToSlash(rel)
			if cur, seen := folders[fi.name]; seen {
				fi.uidValidity = max(fi.uidValidity, cur.uidValidity)
				fi.lastUID = max(fi.lastUID, cur.lastUID)
			}
			folders[fi.name] = fi
			batch = append(batch, m)
			if len(batch) >= 500 {
				if err := st.Upsert(batch); err != nil {
					return err
				}
				total += len(batch)
				batch = batch[:0]
			}
			return nil
		})
		if scanErr != nil {
			return fmt.Errorf("%s: %w", path, scanErr)
		}
		if err := st.Upsert(batch); err != nil {
			return err
		}
		total += len(batch)
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range folders {
		if err := st.SetFolderState(account, f.name, f.rel, f.uidValidity, f.lastUID); err != nil {
			return err
		}
	}
	if err := st.ReapplyHidden(account); err != nil {
		return err
	}
	logf("%s: reindexed %d messages in %d folders (%d without lumanet headers skipped)", account, total, len(folders), skipped)
	return nil
}

func parse(account string, raw []byte) (store.Message, *folderInfo, bool) {
	parsed, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return store.Message{}, nil, false
	}
	h := parsed.Header
	uid, err := strconv.ParseUint(h.Get("X-Lumanet-UID"), 10, 32)
	if err != nil {
		return store.Message{}, nil, false
	}
	folder, err := url.PathUnescape(h.Get("X-Lumanet-Folder"))
	if err != nil || folder == "" {
		return store.Message{}, nil, false
	}
	uv, _ := strconv.ParseUint(h.Get("X-Lumanet-UIDValidity"), 10, 32)

	m := store.Message{
		Account:   account,
		Folder:    folder,
		UID:       uint32(uid),
		MessageID: strings.TrimSpace(h.Get("Message-Id")),
		Flags:     h.Get("X-Lumanet-Flags"),
		Size:      int64(len(raw)),
		Date:      time.Unix(0, 0),
		HasAttach: 0,
	}
	if mimeutil.HasAttachment(raw) {
		m.HasAttach = 1
	}
	if d, err := mail.ParseDate(h.Get("Date")); err == nil {
		m.Date = d
	}
	dec := &mime.WordDecoder{}
	if subj, err := dec.DecodeHeader(h.Get("Subject")); err == nil {
		m.Subject = subj
	} else {
		m.Subject = h.Get("Subject")
	}
	if from, err := mail.ParseAddress(h.Get("From")); err == nil {
		m.FromName = from.Name
		m.FromAddr = strings.ToLower(from.Address)
		if _, host, ok := strings.Cut(m.FromAddr, "@"); ok {
			m.FromDomain = host
		}
	}
	var to []string
	for _, field := range []string{"To", "Cc"} {
		list, err := mail.ParseAddressList(h.Get(field))
		if err != nil {
			continue
		}
		for _, a := range list {
			to = append(to, strings.ToLower(a.Address))
			if a.Name != "" {
				to = append(to, strings.ToLower(a.Name))
			}
		}
	}
	m.To = strings.Join(to, " ")
	return m, &folderInfo{name: folder, uidValidity: uint32(uv), lastUID: uint32(uid)}, true
}

// BackfillAttachments works out the attachment status of messages that were
// indexed before it was recorded, by reading the mbox files. It changes
// nothing else, so read/star state and queued changes stay as they are.
func BackfillAttachments(st *store.Store, account, emailDir string, logf func(string, ...any)) error {
	pending, err := st.PendingAttachInfo(account)
	if err != nil || pending == 0 {
		return err
	}
	done := 0
	err = filepath.WalkDir(emailDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".mbox") {
			return nil
		}
		byFolder := map[string]map[uint32]bool{}
		flush := func() error {
			for folder, status := range byFolder {
				if err := st.SetAttach(account, folder, status); err != nil {
					return err
				}
				done += len(status)
			}
			byFolder = map[string]map[uint32]bool{}
			return nil
		}
		n := 0
		scanErr := mbox.Scan(path, func(_ mbox.Location, msg []byte) error {
			parsed, err := mail.ReadMessage(bytes.NewReader(msg))
			if err != nil {
				return nil
			}
			uid, err := strconv.ParseUint(parsed.Header.Get("X-Lumanet-UID"), 10, 32)
			folder, ferr := url.PathUnescape(parsed.Header.Get("X-Lumanet-Folder"))
			if err != nil || ferr != nil || folder == "" {
				return nil
			}
			if byFolder[folder] == nil {
				byFolder[folder] = map[uint32]bool{}
			}
			byFolder[folder][uint32(uid)] = mimeutil.HasAttachment(msg)
			if n++; n%500 == 0 {
				return flush()
			}
			return nil
		})
		if scanErr != nil {
			return scanErr
		}
		return flush()
	})
	if err != nil {
		return err
	}
	logf("%s: attachment status filled in for %d message(s)", account, done)
	return nil
}
