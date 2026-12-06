// SPDX-License-Identifier: Apache-2.0

package syncer

import (
	"errors"
	"os"
)

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
