// SPDX-License-Identifier: Apache-2.0

// Package filestore keeps CalDAV/CardDAV collections as plain files: one
// folder per calendar or address book holding one .ics/.vcf per item, plus a
// small .collection.json with the server href and sync state.
package filestore

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"

	"lse.group/lumanet/internal/layout"
)

const MetaFile = ".collection.json"

type Meta struct {
	Href      string `json:"href"`
	Name      string `json:"name"`
	Color     string `json:"color,omitempty"`
	SyncToken string `json:"sync_token,omitempty"`
}

// DirName is the folder name of a collection inside the calendar or
// addressbook folder of an account.
func DirName(name, href string) string {
	if name == "" {
		name = path.Base(href)
	}
	return layout.SafeName(name)
}

// ResourceFile is the file name of one item, taken from its server href.
func ResourceFile(href string) string { return layout.SafeName(path.Base(href)) }

// ResourceHref is the inverse of ResourceFile for a collection href.
func ResourceHref(collectionHref, fileName string) string {
	return path.Join(collectionHref, layout.Unescape(fileName))
}

func writeAtomic(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// WriteItem stores one item and returns its path relative to root, slash-separated.
func WriteItem(root, collectionDir, resource string, data []byte) (string, error) {
	rel := path.Join(collectionDir, resource)
	return rel, writeAtomic(filepath.Join(root, filepath.FromSlash(rel)), data)
}

func RemoveItem(root, rel string) error {
	if rel == "" {
		return nil
	}
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func WriteMeta(root, collectionDir string, m Meta) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(root, collectionDir, MetaFile), b)
}

func ReadMeta(dir string) (Meta, error) {
	var m Meta
	b, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}
