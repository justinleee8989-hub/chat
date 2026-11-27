package appupdate

import (
	"bytes"
	"mime/multipart"
	"net/textproto"

	admindb "github.com/openimsdk/chat/pkg/common/db/table/admin"
)

// Response is the multipart/mixed body the app reads for an entry: the signed manifest (with
// the extensions part expo-updates expects next to it) or the signed directive.
func Response(kind, body, signature string) (contentType string, out []byte, err error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part := func(name, signature, content string) error {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", `form-data; name="`+name+`"`)
		h.Set("Content-Type", "application/json; charset=utf-8")
		if signature != "" {
			// Lower case as written: iOS expo-updates looks the part header up case-sensitively,
			// and Set would make it Expo-Signature.
			h["expo-signature"] = []string{signature}
		}
		p, err := w.CreatePart(h)
		if err != nil {
			return err
		}
		_, err = p.Write([]byte(content))
		return err
	}
	if kind == admindb.AppUpdateKindRollback {
		err = part("directive", signature, body)
	} else {
		err = part("manifest", signature, body)
		if err == nil {
			err = part("extensions", "", `{"assetRequestHeaders":{}}`)
		}
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return "", nil, err
	}
	return "multipart/mixed; boundary=" + w.Boundary(), buf.Bytes(), nil
}
