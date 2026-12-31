// Package metadata reads embedded generation settings without decoding image pixels.
package metadata

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"unicode/utf8"
)

// Metadata keeps the human-readable prompts alongside the original ComfyUI JSON.
// A nil Seed distinguishes a missing seed from an explicit zero.
type Metadata struct {
	Prompt         string          `json:"prompt,omitempty"`
	NegativePrompt string          `json:"negative_prompt,omitempty"`
	Seed           *uint64         `json:"seed,omitempty"`
	Model          string          `json:"model,omitempty"`
	Sampler        string          `json:"sampler,omitempty"`
	Workflow       json.RawMessage `json:"workflow,omitempty"`
	PromptGraph    json.RawMessage `json:"prompt_graph,omitempty"`
}

const (
	maxPNGSize    = 512 << 20
	maxTextSize   = 8 << 20
	maxChunks     = 65536
	maxTextChunks = 1024
)

// ErrTooLarge signals that an input exceeded a resource limit.
var ErrTooLarge = errors.New("PNG metadata: resource limit exceeded")

// ParsePNG streams through IEND, checking chunk framing and CRCs, including IDAT.
// It does not decompress or validate pixel data. Limits are 512 MiB for the PNG,
// 65536 chunks (1024 text), 8 MiB each for stored and expanded text across
// all chunks, and 16384 nodes in a prompt graph.
func ParsePNG(r io.Reader) (Metadata, error) {
	var signature [8]byte
	if _, err := io.ReadFull(r, signature[:]); err != nil {
		return Metadata{}, err
	}
	if string(signature[:]) != "\x89PNG\r\n\x1a\n" {
		return Metadata{}, errors.New("invalid PNG signature")
	}
	texts := make(map[string]string)
	var header [8]byte
	var trailer [4]byte
	checksum := crc32.NewIEEE()
	scratch := make([]byte, 32<<10)
	remaining := maxPNGSize - len(signature)
	stored, expanded := maxTextSize, maxTextSize
	hasImage := false
	textChunks := 0
	for i := 0; i < maxChunks; i++ {
		if remaining < 12 {
			return Metadata{}, ErrTooLarge
		}
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return Metadata{}, fmt.Errorf("PNG chunk header: %w", err)
		}
		size := binary.BigEndian.Uint32(header[:4])
		kind := string(header[4:])
		if uint64(size)+12 > uint64(remaining) {
			return Metadata{}, ErrTooLarge
		}
		remaining -= int(size) + 12
		if (i == 0) != (kind == "IHDR") || (kind == "IHDR" && size != 13) {
			return Metadata{}, errors.New("invalid PNG header chunk")
		}
		checksum.Reset()
		checksum.Write(header[4:])
		var data []byte
		switch kind {
		case "tEXt", "iTXt", "zTXt":
			stored -= int(size)
			textChunks++
			if stored < 0 || textChunks > maxTextChunks {
				return Metadata{}, ErrTooLarge
			}
			data = make([]byte, int(size))
			if _, err := io.ReadFull(r, data); err != nil {
				return Metadata{}, fmt.Errorf("PNG %s: %w", kind, err)
			}
			checksum.Write(data)
		default:
			n, err := io.CopyBuffer(checksum, io.LimitReader(r, int64(size)), scratch)
			if err != nil {
				return Metadata{}, err
			}
			if n != int64(size) {
				return Metadata{}, io.ErrUnexpectedEOF
			}
		}
		if _, err := io.ReadFull(r, trailer[:]); err != nil {
			return Metadata{}, fmt.Errorf("PNG %q CRC: %w", kind, err)
		}
		if checksum.Sum32() != binary.BigEndian.Uint32(trailer[:]) {
			return Metadata{}, fmt.Errorf("PNG %q CRC mismatch", kind)
		}
		switch kind {
		case "IEND":
			if size != 0 || !hasImage {
				return Metadata{}, errors.New("invalid PNG end or missing image data")
			}
			return extract(texts)
		case "IDAT":
			hasImage = true
		case "tEXt", "iTXt", "zTXt":
			key, value, err := decodeText(kind, data, expanded)
			if err != nil {
				return Metadata{}, fmt.Errorf("PNG %s: %w", kind, err)
			}
			expanded -= len(value)
			switch key {
			case "prompt", "workflow", "parameters":
				texts[key] = value
			}
		}
	}
	return Metadata{}, ErrTooLarge
}

func decodeText(kind string, data []byte, limit int) (string, string, error) {
	invalid := errors.New("invalid text chunk")
	key, data, ok := bytes.Cut(data, []byte{0})
	if !ok || len(key) < 1 || len(key) > 79 {
		return "", "", invalid
	}
	compressed := false
	switch kind {
	case "iTXt":
		if len(data) < 2 || data[0] > 1 || data[1] != 0 {
			return "", "", invalid
		}
		compressed = data[0] == 1
		// Language tag and translated keyword are each NUL terminated.
		_, data, ok = bytes.Cut(data[2:], []byte{0})
		if !ok {
			return "", "", invalid
		}
		_, data, ok = bytes.Cut(data, []byte{0})
		if !ok {
			return "", "", invalid
		}
	case "zTXt":
		if len(data) < 1 || data[0] != 0 {
			return "", "", invalid
		}
		compressed = true
		data = data[1:]
	}
	if compressed {
		input := bytes.NewReader(data)
		zr, err := zlib.NewReader(input)
		if err != nil {
			return "", "", err
		}
		defer zr.Close()
		data, err = io.ReadAll(io.LimitReader(zr, int64(limit)+1))
		if err != nil {
			return "", "", err
		}
		if len(data) > limit {
			return "", "", ErrTooLarge
		}
		if input.Len() != 0 {
			return "", "", invalid
		}
	}
	if len(data) > limit {
		return "", "", ErrTooLarge
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return "", "", invalid
	}
	value := string(data)
	if !utf8.Valid(data) {
		if kind == "iTXt" {
			return "", "", invalid
		}
		// tEXt and zTXt specify Latin-1. Some generators emit UTF-8 directly.
		var b strings.Builder
		for _, ch := range data {
			b.WriteRune(rune(ch))
			if b.Len() > limit {
				return "", "", ErrTooLarge
			}
		}
		value = b.String()
	}
	return strings.ToLower(string(key)), value, nil
}
