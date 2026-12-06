// SPDX-License-Identifier: Apache-2.0

package store

import "testing"

func TestParseQuery(t *testing.T) {
	q := ParseQuery(`domain:Reddit.com subject:"solar call" from:rebekah invoice "paid in full" unknown:thing`)
	if q.FromDomain != "Reddit.com" || q.Subject != "solar call" || q.From != "rebekah" {
		t.Fatalf("operators: %+v", q)
	}
	if q.Text != `invoice paid in full unknown:thing` {
		t.Fatalf("free text: %q", q.Text)
	}
	if q := ParseQuery(`folder:Archive account:store`); q.Folder != "Archive" || q.Account != "store" || q.Text != "" {
		t.Fatalf("folder/account: %+v", q)
	}
	if q := ParseQuery(`from:`); q.From != "" || q.Text != "from:" {
		t.Fatalf("empty value must fall back to text: %+v", q)
	}
	if q := ParseQuery(``); q != (Query{}) {
		t.Fatalf("empty input: %+v", q)
	}
}
