// SPDX-License-Identifier: Apache-2.0

package store

import "strings"

// ParseQuery turns what a user types in the search box into a Query.
//
//	from:alice  domain:reddit.com  to:bob  subject:"solar call"
//	folder:Archive  account:store  anything else is full-text
//
// Values may be quoted. Unknown "key:" words stay part of the full-text query.
func ParseQuery(input string) Query {
	var q Query
	var text []string
	for _, tok := range tokenize(input) {
		key, val, ok := strings.Cut(tok, ":")
		if !ok || val == "" {
			text = append(text, strings.Trim(tok, `"`))
			continue
		}
		val = strings.Trim(val, `"`)
		switch strings.ToLower(key) {
		case "from":
			q.From = val
		case "domain", "fromdomain", "from-domain":
			q.FromDomain = val
		case "to":
			q.To = val
		case "subject":
			q.Subject = val
		case "folder":
			q.Folder = val
		case "account":
			q.Account = val
		default:
			text = append(text, tok)
		}
	}
	q.Text = strings.Join(text, " ")
	return q
}

// tokenize splits on spaces but keeps "quoted phrases" (also after key:) together.
func tokenize(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && !inQuote:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}
