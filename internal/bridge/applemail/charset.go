package applemail

import (
	"io"
	"mime"
	"strings"
	"unicode/utf8"
)

// decodeCharset turns bytes in a named character set into text. UTF-8, US-ASCII, ISO-8859-1 and
// Windows-1252 are handled exactly; anything else is kept if it is valid UTF-8 and otherwise read as
// Windows-1252, which is right for most Western mail and never fails.
func decodeCharset(data []byte, charset string) string {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "iso8859-1", "latin1", "l1":
		return latin1(data, false)
	case "windows-1252", "cp1252", "iso-8859-15":
		return latin1(data, true)
	}
	if utf8.Valid(data) {
		return string(data)
	}
	return latin1(data, true)
}

// windows1252 maps bytes 0x80 to 0x9F, where Windows-1252 differs from ISO-8859-1.
var windows1252 = [32]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0x017D, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0x017E, 0x0178,
}

func latin1(data []byte, windows bool) string {
	var sb strings.Builder
	sb.Grow(len(data))
	for _, c := range data {
		switch {
		case windows && c >= 0x80 && c <= 0x9F:
			sb.WriteRune(windows1252[c-0x80])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

// mailCharsetReader lets the standard library decode header words (=?windows-1252?Q?...?=) in the
// same character sets.
func mailCharsetReader(charset string, input io.Reader) (io.Reader, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxHeaderBytes))
	if err != nil {
		return nil, err
	}
	return strings.NewReader(decodeCharset(data, charset)), nil
}

var headerWords = &mime.WordDecoder{CharsetReader: mailCharsetReader}

// decodeHeaderValue decodes encoded words in a header value; on failure it returns the value as is.
func decodeHeaderValue(v string) string {
	out, err := headerWords.DecodeHeader(v)
	if err != nil {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(out)
}
