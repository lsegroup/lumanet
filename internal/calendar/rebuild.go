// SPDX-License-Identifier: Apache-2.0

package calendar

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/emersion/go-ical"

	"lse.group/lumanet/internal/filestore"
)

// Rebuild recreates the account's calendar index from the .ics files under
// root (~/.lumanet/<account>/calendar). The files are the source of truth.
func Rebuild(st *Store, account, root string, logf Logf) error {
	if _, err := st.db.Exec(`DELETE FROM cal_events WHERE account = ?`, account); err != nil {
		return err
	}
	if _, err := st.db.Exec(`DELETE FROM cal_collections WHERE account = ?`, account); err != nil {
		return err
	}
	dirs, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	events, skipped := 0, 0
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		meta, err := filestore.ReadMeta(filepath.Join(root, d.Name()))
		if err != nil {
			logf("%s: %s has no %s, skipped", account, d.Name(), filestore.MetaFile)
			continue
		}
		if _, err := st.db.Exec(`INSERT INTO cal_collections (account, href, name, color, sync_token) VALUES (?, ?, ?, ?, ?)`,
			account, meta.Href, meta.Name, meta.Color, meta.SyncToken); err != nil {
			return err
		}
		files, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			return err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".ics") {
				continue
			}
			file, err := os.Open(filepath.Join(root, d.Name(), f.Name()))
			if err != nil {
				return err
			}
			cal, err := ical.NewDecoder(file).Decode()
			file.Close()
			if err != nil {
				skipped++
				continue
			}
			ev, err := Index(account, meta.Href, filestore.ResourceHref(meta.Href, f.Name()), "", cal)
			if err != nil {
				skipped++
				continue
			}
			if err := st.putRow(ev, path.Join(d.Name(), f.Name())); err != nil {
				return err
			}
			events++
		}
	}
	logf("%s: reindexed %d events (%d unreadable or not events skipped)", account, events, skipped)
	return nil
}
