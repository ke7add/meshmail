package main

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
)

// tabIcon draws the small picture in the browser tab with up to two counts on
// it: unread mail on the left, new chat lines on the right. They differ in
// place, colour and shape, as the picture may be only 16 pixels wide. The exact
// numbers are in the tab's title, so here more than nine is "9+".
func tabIcon(logo []byte, mail, chat int) []byte {
	if mail <= 0 && chat <= 0 {
		return logo
	}
	var b bytes.Buffer
	b.Write(bytes.TrimSuffix(bytes.TrimSpace(logo), []byte("</svg>")))
	badge := func(n, x, w, round int, fill, ink string) {
		t, size, fit := strconv.Itoa(n), 84, ""
		if n > 9 {
			t, size, fit = "9+", 70, fmt.Sprintf(` textLength="%d" lengthAdjust="spacingAndGlyphs"`, w-10)
		}
		fmt.Fprintf(&b, `<rect x="%d" y="54" width="%d" height="74" rx="%d" fill="%s"/>`, x, w, round, fill)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="Arial,Helvetica,sans-serif" font-weight="bold" font-size="%d" text-anchor="middle" fill="%s"%s>%s</text>`, x+w/2, 91+size*36/100, size, ink, fit, t)
	}
	if mail > 0 {
		badge(mail, 0, 62, 8, "#c62f0c", "#fff")
	}
	if chat > 0 {
		badge(chat, 66, 62, 30, "#00707a", "#fff")
	}
	b.WriteString("</svg>")
	return b.Bytes()
}

func serveIcon(logo []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := func(k string) int { v, _ := strconv.Atoi(r.URL.Query().Get(k)); return v }
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Write(tabIcon(logo, n("mail"), n("chat")))
	}
}
