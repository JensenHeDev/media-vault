package metadata

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"strings"
	"testing"
)

func chunk(kind string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(b, kind...)
	b = append(b, data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// Generate actual PNG image data on every run. Insert ancillary chunks after
// IDAT so tests also exercise readers that stop scanning at the first IDAT.
func fixture(t testing.TB, chunks ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	img := image.NewGray(image.Rect(0, 0, 3, 2))
	img.Pix[0] = 231
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	size := b.Len() - 12
	data := bytes.Clone(b.Bytes()[:size])
	for _, c := range chunks {
		data = append(data, c...)
	}
	return append(data, b.Bytes()[size:]...)
}

func compressed(t testing.TB, s string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	if _, err := io.WriteString(z, s); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func international(t testing.TB, name, s string, compress bool) []byte {
	data := []byte(s)
	var flag byte
	if compress {
		data = compressed(t, s)
		flag = 1
	}
	header := append([]byte(name), 0, flag, 0)
	header = append(header, "zh-CN\x00说明\x00"...)
	return chunk("iTXt", append(header, data...))
}

func parseFixture(t testing.TB, chunks ...[]byte) Metadata {
	t.Helper()
	data := fixture(t, chunks...)
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("test PNG: %v", err)
	}
	got, err := ParsePNG(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPNGWithoutSettings(t *testing.T) {
	m := parseFixture(t, chunk("tEXt", []byte("Author\x00test")))
	data, err := json.Marshal(m)
	if err != nil || string(data) != "{}" {
		t.Fatalf("metadata = %s, %v", data, err)
	}
}

func TestStableDiffusion(t *testing.T) {
	const params = "cliffs, sea\r\nat night\r\nNegative prompt: fog,\r\nrain\r\nSteps: 30, Sampler: DPM++ 2M Karras, CFG scale: 6, Seed: 0, Size: 1024x512, Model hash: 111, Model: test-v1"
	for name, c := range map[string][]byte{
		"text":                     chunk("tEXt", []byte("parameters\x00"+params)),
		"compressed":               chunk("zTXt", append([]byte("parameters\x00\x00"), compressed(t, params)...)),
		"international":            international(t, "parameters", params, false),
		"international compressed": international(t, "parameters", params, true),
	} {
		t.Run(name, func(t *testing.T) {
			m := parseFixture(t, c)
			if m.Prompt != "cliffs, sea\nat night" || m.NegativePrompt != "fog,\nrain" || m.Seed == nil || *m.Seed != 0 || m.Model != "test-v1" || m.Sampler != "DPM++ 2M Karras" {
				t.Fatalf("unexpected metadata: %+v", m)
			}
			data, err := json.Marshal(m)
			if err != nil || !bytes.Contains(data, []byte(`"seed":0`)) {
				t.Fatalf("seed not preserved: %s", data)
			}
		})
	}
}

func TestTextEncoding(t *testing.T) {
	m := parseFixture(t, chunk("tEXt", []byte("parameters\x00caf\xe9\nSteps: 20, Seed: 18446744073709551616")))
	if m.Prompt != "café" || m.Seed != nil {
		t.Fatalf("unexpected metadata: %+v", m)
	}
	m = parseFixture(t, international(t, "prompt", "山与海", true))
	if m.Prompt != "山与海" || m.PromptGraph != nil {
		t.Fatalf("unexpected metadata: %+v", m)
	}
}

func TestInvalidPNG(t *testing.T) {
	good := fixture(t, chunk("tEXt", []byte("prompt\x00test")))
	for i := range len(good) {
		if _, err := ParsePNG(bytes.NewReader(good[:i])); err == nil {
			t.Fatalf("accepted truncation at %d", i)
		}
	}
	for _, i := range []int{0, 18, bytes.Index(good, []byte("IDAT")) + 4, bytes.Index(good, []byte("test")), len(good) - 1} {
		data := bytes.Clone(good)
		data[i] ^= 1
		if _, err := ParsePNG(bytes.NewReader(data)); err == nil {
			t.Fatalf("accepted corruption at %d", i)
		}
	}
	invalid := [][]byte{
		chunk("tEXt", []byte("prompt\x00{\"1\":{},\"1\":{}}")),
		chunk("tEXt", []byte("no separator")),
		chunk("tEXt", []byte("workflow\x00{")),
		chunk("tEXt", []byte("prompt\x00{")),
		chunk("iTXt", []byte("prompt\x00\x00")),
		chunk("iTXt", []byte("prompt\x00\x02\x00\x00\x00text")),
		chunk("iTXt", []byte("prompt\x00\x00\x01\x00\x00text")),
		chunk("iTXt", []byte("prompt\x00\x00\x00en\x00missing")),
		chunk("iTXt", []byte("prompt\x00\x00\x00\x00\x00\xff")),
		chunk("iTXt", []byte("prompt\x00\x01\x00\x00\x00not-zlib")),
		chunk("zTXt", append([]byte("prompt\x00\x00"), compressed(t, "x")[:5]...)),
	}
	for i, c := range invalid {
		if _, err := ParsePNG(bytes.NewReader(fixture(t, c))); err == nil {
			t.Errorf("accepted bad text chunk %d", i)
		}
	}
}

func TestPNGLimits(t *testing.T) {
	expanded := international(t, "parameters", strings.Repeat("a", maxTextSize/2+1), true)
	oversized := []byte{0xff, 0xff, 0xff, 0xff, 'i', 'T', 'X', 't'}
	overText := append(binary.BigEndian.AppendUint32(nil, maxTextSize+1), "tEXt"...)
	many := bytes.Repeat(chunk("tEXt", []byte("comment\x00")), maxTextChunks+1)
	for _, input := range [][]byte{fixture(t, expanded, expanded), fixture(t, oversized), fixture(t, overText), fixture(t, many)} {
		if _, err := ParsePNG(bytes.NewReader(input)); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("got %v, want ErrTooLarge", err)
		}
	}
}

func FuzzParsePNG(f *testing.F) {
	f.Add(fixture(f, international(f, "prompt", "sky", true)))
	f.Add([]byte("other"))
	f.Fuzz(func(t *testing.T, input []byte) {
		m, err := ParsePNG(bytes.NewReader(input))
		if err == nil {
			if _, err := json.Marshal(m); err != nil {
				t.Fatal(err)
			}
		}
	})
}
