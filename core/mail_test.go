package core

import (
	"bytes"
	"testing"
)

// A file is carried in the text of a message, so changing it, its name or its
// size on the way breaks the author's signature.
func TestChangedMailRefused(t *testing.T) {
	a := signNode(t, "QK1AAA")
	it, err := a.Compose(MustAddr("QK2BBB"), "roster", "Here.\n----- file: list.csv (5 bytes), base64 -----\naGVsbG8=\n----- end of file -----")
	if err != nil {
		t.Fatal(err)
	}
	good := it.Mail.Encode()
	if m, err := DecodeMail(good); err != nil || m.Body != it.Mail.Body {
		t.Fatal("not read back whole: ", err)
	}
	for _, part := range []string{"roster", "Here", "list.csv", "5 bytes", "aGVsbG8"} {
		i := bytes.Index(good, []byte(part))
		if i < 0 {
			t.Fatal("not found: ", part)
		}
		bad := append([]byte(nil), good...)
		bad[i] ^= 1
		if _, err := DecodeMail(bad); err == nil {
			t.Errorf("accepted with %q changed", part)
		}
	}
}
