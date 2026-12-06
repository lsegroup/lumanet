// SPDX-License-Identifier: Apache-2.0

package contacts

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav/carddav"

	"lse.group/lumanet/internal/filestore"
)

// Rebuild recreates the account's contact index from the .vcf files under
// root (~/.lumanet/<account>/addressbook). The files are the source of truth.
func Rebuild(st *Store, account, root string, logf Logf) error {
	if _, err := st.db.Exec(`DELETE FROM ab_contacts WHERE account = ?`, account); err != nil {
		return err
	}
	if _, err := st.db.Exec(`DELETE FROM ab_books WHERE account = ?`, account); err != nil {
		return err
	}
	dirs, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	count, skipped := 0, 0
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		meta, err := filestore.ReadMeta(filepath.Join(root, d.Name()))
		if err != nil {
			logf("%s: %s has no %s, skipped", account, d.Name(), filestore.MetaFile)
			continue
		}
		if _, err := st.db.Exec(`INSERT INTO ab_books (account, href, name, sync_token) VALUES (?, ?, ?, ?)`,
			account, meta.Href, meta.Name, meta.SyncToken); err != nil {
			return err
		}
		files, err := os.ReadDir(filepath.Join(root, d.Name()))
		if err != nil {
			return err
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(strings.ToLower(f.Name()), ".vcf") {
				continue
			}
			file, err := os.Open(filepath.Join(root, d.Name(), f.Name()))
			if err != nil {
				return err
			}
			card, err := vcard.NewDecoder(file).Decode()
			file.Close()
			if err != nil {
				skipped++
				continue
			}
			c, err := toContact(account, meta.Href, carddav.AddressObject{
				Path: filestore.ResourceHref(meta.Href, f.Name()), Card: card,
			})
			if err != nil {
				skipped++
				continue
			}
			if err := st.putRow(c, path.Join(d.Name(), f.Name())); err != nil {
				return err
			}
			count++
		}
	}
	logf("%s: reindexed %d contacts (%d unreadable skipped)", account, count, skipped)
	return nil
}
