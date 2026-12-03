package transfer

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"

	"github.com/codecollab-co/dbview/core/errs"
)

// Format names a file format.
type Format string

// The formats. Import reads csv, tsv, json, jsonl, xlsx and sql; export writes all but sql-as-script is its own format.
const (
	FormatCSV      Format = "csv"
	FormatTSV      Format = "tsv"
	FormatJSON     Format = "json"
	FormatJSONL    Format = "jsonl"
	FormatSQL      Format = "sql"
	FormatMarkdown Format = "markdown"
	FormatXLSX     Format = "xlsx"
)

// Encodings an export may use. Import detects a byte order mark and otherwise uses UTF-8, or Windows-1252
// when the bytes are not valid UTF-8 and no encoding was given.
const (
	EncUTF8    = "utf-8"
	EncUTF8BOM = "utf-8-bom"
	EncUTF16LE = "utf-16le"
	EncUTF16BE = "utf-16be"
	EncLatin1  = "iso-8859-1"
	EncCP1252  = "windows-1252"
)

func textEncoding(name string) (encoding.Encoding, bool) {
	switch strings.ToLower(name) {
	case "", EncUTF8, EncUTF8BOM:
		return nil, true
	case EncUTF16LE:
		return unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), true
	case EncUTF16BE:
		return unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), true
	case EncLatin1, "latin1":
		return charmap.ISO8859_1, true
	case EncCP1252, "cp1252":
		return charmap.Windows1252, true
	}
	return nil, false
}

func checkEncoding(name string) error {
	if _, ok := textEncoding(name); !ok {
		return errs.Newf(errs.InvalidArgument, "The encoding %q is not supported.", name).WithDetail("field: encoding").
			WithHint("Use utf-8, utf-8-bom, utf-16le, utf-16be, iso-8859-1 or windows-1252.")
	}
	return nil
}

// formatFromPath guesses the import format from the file name (a .gz suffix is ignored).
func formatFromPath(path string) (Format, bool) {
	p := strings.ToLower(strings.TrimSuffix(strings.ToLower(path), ".gz"))
	switch filepath.Ext(p) {
	case ".csv", ".txt":
		return FormatCSV, true
	case ".tsv", ".tab":
		return FormatTSV, true
	case ".json":
		return FormatJSON, true
	case ".jsonl", ".ndjson":
		return FormatJSONL, true
	case ".xlsx", ".xlsm":
		return FormatXLSX, true
	case ".sql":
		return FormatSQL, true
	}
	return "", false
}

// countReader counts the bytes read from the file itself (compressed size for a .gz), which drives progress.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// source is an opened input file seen as UTF-8 text.
type source struct {
	text     io.Reader // decoded text
	counter  *countReader
	size     int64
	encoding string // what was used: utf-8, utf-8 (bom), utf-16le, windows-1252, ...
	closers  []io.Closer
}

func (s *source) close() {
	for i := len(s.closers) - 1; i >= 0; i-- {
		_ = s.closers[i].Close()
	}
}

// openSource opens path as text. encName may be empty (detect). A .gz file is decompressed.
func openSource(path, encName string) (*source, error) {
	if err := checkEncoding(encName); err != nil {
		return nil, err
	}
	f, err := os.Open(path) // #nosec G304 -- the path is the user's choice
	if err != nil {
		return nil, fileErr("open", path, err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fileErr("read", path, err)
	}
	if st.IsDir() {
		_ = f.Close()
		return nil, errs.Newf(errs.InvalidArgument, "%s is a folder, not a file.", path)
	}
	s := &source{size: st.Size(), closers: []io.Closer{f}}
	s.counter = &countReader{r: f}
	var r io.Reader = s.counter
	if strings.HasSuffix(strings.ToLower(path), ".gz") {
		gz, err := gzip.NewReader(r)
		if err != nil {
			s.close()
			return nil, errs.Wrap(errs.InvalidArgument, "The file is not valid gzip.", err)
		}
		s.closers = append(s.closers, gz)
		r = gz
	}
	br := bufio.NewReaderSize(r, 256<<10)
	head, _ := br.Peek(64 << 10)
	var enc encoding.Encoding
	switch {
	case len(head) >= 3 && head[0] == 0xEF && head[1] == 0xBB && head[2] == 0xBF:
		_, _ = br.Discard(3)
		s.encoding = EncUTF8BOM
	case len(head) >= 2 && head[0] == 0xFF && head[1] == 0xFE:
		_, _ = br.Discard(2)
		enc, s.encoding = unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM), EncUTF16LE
	case len(head) >= 2 && head[0] == 0xFE && head[1] == 0xFF:
		_, _ = br.Discard(2)
		enc, s.encoding = unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM), EncUTF16BE
	case encName != "":
		enc, _ = textEncoding(encName)
		s.encoding = strings.ToLower(encName)
	case utf8Prefix(head):
		s.encoding = EncUTF8
	default:
		enc, s.encoding = charmap.Windows1252, EncCP1252+" (guessed: the file is not valid UTF-8)"
	}
	if enc != nil {
		s.text = enc.NewDecoder().Reader(br)
	} else {
		s.text = br
	}
	return s, nil
}

// utf8Prefix reports whether b is valid UTF-8, allowing the last rune to be cut short (b is the start of a longer file).
func utf8Prefix(b []byte) bool {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if tail := b[len(b)-i:]; utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return utf8.Valid(b[:len(b)-i])
			}
			break
		}
	}
	return utf8.Valid(b)
}

func fileErr(doing, path string, err error) error {
	switch {
	case os.IsNotExist(err):
		return errs.Newf(errs.NotFound, "The file %s does not exist.", path)
	case os.IsPermission(err):
		return errs.Newf(errs.PermissionDenied, "DBView may not %s %s.", doing, path)
	}
	return errs.Wrap(errs.Internal, "Could not "+doing+" "+path+".", err)
}

// fileHash returns the SHA-256 of a file, which a resumed import compares to know it is the same file.
func fileHash(path string) (string, error) {
	f, err := os.Open(path) // #nosec G304 -- the path is the user's choice
	if err != nil {
		return "", fileErr("open", path, err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fileErr("read", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sink is an output file written through an optional text encoder and gzip. It writes to path+".part"
// and renames when finished, so a cancelled or failed export never leaves a half file under the real name.
type sink struct {
	text   io.Writer // UTF-8 goes in here
	raw    io.Writer // bytes go in here (XLSX); below the text encoder, above gzip
	file   *os.File
	tmp    string
	final  string
	hash   hash.Hash
	closed []io.Closer // in the order to close: encoder, gzip
	hw     *hashCount
}

type hashCount struct {
	w io.Writer
	h hash.Hash
	n int64
}

func (h *hashCount) Write(p []byte) (int, error) {
	n, err := h.w.Write(p)
	h.h.Write(p[:n])
	h.n += int64(n)
	return n, err
}

// newSink creates the output. It refuses an existing file unless overwrite is set.
func newSink(path, encName string, gz, overwrite bool) (*sink, error) {
	if err := checkEncoding(encName); err != nil {
		return nil, err
	}
	if path == "" {
		return nil, errs.New(errs.InvalidArgument, "An output path is required.").WithDetail("field: path")
	}
	if !overwrite {
		if _, err := os.Lstat(path); err == nil {
			return nil, errs.Newf(errs.Conflict, "%s already exists.", path).WithHint("Choose another name, or allow overwriting.")
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fileErr("create the folder for", path, err)
	}
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- the path is the user's choice
	if err != nil {
		return nil, fileErr("write", path, err)
	}
	s := &sink{file: f, tmp: tmp, final: path, hash: sha256.New()}
	s.hw = &hashCount{w: f, h: s.hash}
	var w io.Writer = s.hw
	if gz {
		zw := gzip.NewWriter(w) // header has no time and no name, so the bytes are the same on every run
		s.closed = append(s.closed, zw)
		w = zw
	}
	s.raw = w
	enc, _ := textEncoding(encName)
	switch strings.ToLower(encName) {
	case EncUTF8BOM:
		if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
			s.abort()
			return nil, fileErr("write", path, err)
		}
	case EncUTF16LE:
		_, _ = w.Write([]byte{0xFF, 0xFE})
	case EncUTF16BE:
		_, _ = w.Write([]byte{0xFE, 0xFF})
	}
	if enc != nil {
		ew := enc.NewEncoder().Writer(w)
		if c, ok := ew.(io.Closer); ok {
			s.closed = append([]io.Closer{c}, s.closed...)
		}
		s.text = ew
	} else {
		s.text = w
	}
	return s, nil
}

func (s *sink) close() error {
	var first error
	for _, c := range s.closed {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	s.closed = nil
	if err := s.file.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

// commit finishes the file and moves it to its name.
func (s *sink) commit() error {
	if err := s.close(); err != nil {
		_ = os.Remove(s.tmp)
		return fileErr("write", s.final, err)
	}
	if err := os.Rename(s.tmp, s.final); err != nil {
		_ = os.Remove(s.tmp)
		return fileErr("write", s.final, err)
	}
	return nil
}

// abort throws the partial file away.
func (s *sink) abort() {
	_ = s.close()
	_ = os.Remove(s.tmp)
}

func (s *sink) bytes() int64   { return s.hw.n }
func (s *sink) sha256() string { return hex.EncodeToString(s.hash.Sum(nil)) }
