package sharing

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"
)

type qrCase struct {
	URL     string   `json:"url"`
	Version int      `json:"version"`
	Error   string   `json:"error"`
	Mask    int      `json:"mask"`
	Matrix  []string `json:"matrix"`
	SVG     string   `json:"svg"`
}

// TestQRMatchesSegno checks every case that tools/parity/gen_qr_cases.py
// recorded from segno: the same matrix, and the same inline SVG as
// segno.make(url, error="m").svg_inline(scale=1, border=2, dark="#000",
// light="#fff", omitsize=True).
func TestQRMatchesSegno(t *testing.T) {
	raw, err := os.ReadFile("testdata/qr_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []qrCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 200 {
		t.Fatalf("only %d cases in testdata/qr_cases.json", len(cases))
	}
	for _, c := range cases {
		q, err := EncodeQR(c.URL)
		if err != nil {
			t.Errorf("%q: %v", c.URL, err)
			continue
		}
		if q.Size() != 4*c.Version+17 {
			t.Errorf("%q: size %d, segno has version %d", c.URL, q.Size(), c.Version)
			continue
		}
		rows := make([]string, q.Size())
		for i, row := range q.Modules {
			var sb strings.Builder
			for _, dark := range row {
				if dark {
					sb.WriteByte('1')
				} else {
					sb.WriteByte('0')
				}
			}
			rows[i] = sb.String()
		}
		if strings.Join(rows, "\n") != strings.Join(c.Matrix, "\n") {
			t.Errorf("%q: matrix differs from segno (version %d, error %s, mask %d)", c.URL, c.Version, c.Error, c.Mask)
			continue
		}
		w := strconv.Itoa(q.Size() + 4)
		svg := `<svg viewBox="0 0 ` + w + ` ` + w + `" class="segno"><path fill="#fff" d="M0 0h` + w + `v` + w + `h-` + w +
			`z"/><path class="qrline" stroke="#000" d="` + q.SVGPath(2) + `"/></svg>`
		if svg != strings.TrimSpace(c.SVG) {
			t.Errorf("%q: SVG differs from segno\n got: %.200s\nwant: %.200s", c.URL, svg, strings.TrimSpace(c.SVG))
		}
	}
}

func TestEncodeQRRefusesOtherModes(t *testing.T) {
	for _, text := range []string{
		"",
		"12345678901234567890",          // numeric mode
		"HTTP://CAFFEINE.TEST/J/BCDFGH", // alphanumeric mode
		"http://café.test/j/BCDFGH",     // not ASCII
		"http://ab.c/j",                 // fits a Micro QR Code
	} {
		if _, err := EncodeQR(text); err == nil {
			t.Errorf("EncodeQR(%q) succeeded, want an error", text)
		}
	}
}
