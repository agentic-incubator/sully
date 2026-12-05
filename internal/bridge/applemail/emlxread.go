package applemail

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// maxEmlxBytes caps how much of one message file is read into memory. Nothing read here is ever
// written anywhere.
const maxEmlxBytes = 64 << 20

// parseEmlx returns the mail message inside an .emlx file's bytes.
//
// The byte count on the first line says where the message ends. When the count is wrong (larger than
// the file) the message is taken to run up to Mail's trailing property list, or to the end.
func parseEmlx(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("the message file is empty")
	}
	newline := bytes.IndexByte(data, '\n')
	if newline < 0 {
		return nil, errors.New("the message file has no first line")
	}
	count, err := strconv.ParseInt(strings.TrimSpace(string(data[:newline])), 10, 64)
	if err != nil || count < 0 {
		return nil, fmt.Errorf("the message file does not start with a byte count")
	}
	rest := data[newline+1:]
	if count <= int64(len(rest)) {
		return rest[:count], nil
	}
	return rest[:plistStart(rest)], nil
}

// plistStart finds where Mail's trailing property list begins, or the end of the data. Only a
// property list at the very end counts; one quoted inside a message does not.
func plistStart(data []byte) int {
	closing := []byte("</plist>")
	end := bytes.LastIndex(data, closing)
	if end < 0 || len(bytes.TrimSpace(data[end+len(closing):])) != 0 {
		return len(data)
	}
	for _, marker := range []string{"<?xml", "<plist"} {
		if i := bytes.LastIndex(data[:end], []byte(marker)); i >= 0 {
			return i
		}
	}
	return len(data)
}

// readEmlx reads a message file and returns the mail message inside it.
func readEmlx(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxEmlxBytes))
	if err != nil {
		return nil, err
	}
	return parseEmlx(data)
}
