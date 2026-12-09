// SPDX-License-Identifier: Apache-2.0

package ui

import (
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"

	"lse.group/lumanet/internal/mail/send"
)

func TestDecodeInline(t *testing.T) {
	png := base64.StdEncoding.EncodeToString([]byte{137, 80, 78, 71, 13, 10, 26, 10})
	ok := func(in ...sendInline) ([]send.Inline, int) {
		w := httptest.NewRecorder()
		out, good := decodeInline(w, in, nil)
		if good {
			return out, 200
		}
		return nil, w.Code
	}
	if out, code := ok(sendInline{CID: "image1.png@lumanet", Name: "image1.png", Data: png}); code != 200 || len(out) != 1 || out[0].Name != "image1.png" || len(out[0].Data) != 8 {
		t.Fatalf("valid picture: %v %d", out, code)
	}
	for name, im := range map[string]sendInline{
		"foreign cid":  {CID: "x@evil.example", Name: "a.png", Data: png},
		"not an image": {CID: "a.png@lumanet", Name: "a.exe", Data: png},
		"bad base64":   {CID: "a.png@lumanet", Name: "a.png", Data: "***"},
		"header cid":   {CID: "a\r\nX: y@lumanet", Name: "a.png", Data: png},
	} {
		if _, code := ok(im); code != 400 {
			t.Errorf("%s: code %d", name, code)
		}
	}
	big := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", maxInlineImage+1)))
	if _, code := ok(sendInline{CID: "a.png@lumanet", Name: "a.png", Data: big}); code != 413 {
		t.Errorf("oversize picture: code %d", code)
	}
}
