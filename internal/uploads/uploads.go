package uploads

import (
	"cmp"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrOff      = errors.New("uploads: turned off")
	ErrTooLarge = errors.New("uploads: the file is too large")
	ErrEmpty    = errors.New("uploads: the file is empty")
	ErrNotFound = errors.New("uploads: no such file")
)

const (
	tokenBytes    = 10
	tokenLength   = 16
	maxNameLength = 100
	maxExtension  = 16
	unnamed       = "file"
	staged        = "tmp-"
	sniffLength   = 512
	plainText     = "text/plain"
	unknownType   = "application/octet-stream"
)

var tokens = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

var shown = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true,
	"video/mp4": true, "video/webm": true,
	"audio/mpeg": true, "audio/wave": true, "audio/aiff": true, "application/ogg": true,
}

var named = map[string]string{
	".avif": "image/avif", ".flac": "audio/flac", ".m4a": "audio/mp4", ".mov": "video/quicktime", ".opus": "audio/ogg",
}

type Store struct {
	root  *os.Root
	limit int64
}

type Saved struct {
	Token string
	Name  string
	Size  int64
}

type File struct {
	io.ReadSeekCloser
	Name     string
	Type     string
	Inline   bool
	Modified time.Time
}

func Open(dir string, limit int64) (*Store, error) {
	if limit > 0 {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create uploads folder: %w", err)
		}
	}
	root, err := os.OpenRoot(dir)
	if limit <= 0 && errors.Is(err, os.ErrNotExist) {
		return &Store{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open uploads folder: %w", err)
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("read uploads folder: %w", err)
	}
	for _, entry := range entries {
		if token, ok := strings.CutPrefix(entry.Name(), staged); ok && entry.IsDir() && validToken(token) {
			if err := root.RemoveAll(entry.Name()); err != nil {
				_ = root.Close()
				return nil, fmt.Errorf("clear an unfinished upload: %w", err)
			}
		}
	}
	if limit <= 0 {
		return &Store{}, root.Close()
	}
	return &Store{root: root, limit: limit}, nil
}

func (s *Store) Close() error {
	if s.root == nil {
		return nil
	}
	return s.root.Close()
}

func (s *Store) Limit() int64 { return s.limit }

func (s *Store) Save(name string, body io.Reader, track func(*os.File)) (Saved, error) {
	if s.limit == 0 {
		return Saved{}, ErrOff
	}
	random := make([]byte, tokenBytes)
	if _, err := rand.Read(random); err != nil {
		return Saved{}, fmt.Errorf("uploads: %w", err)
	}
	saved := Saved{Token: tokens.EncodeToString(random), Name: CleanName(name)}
	staging := staged + saved.Token
	if err := s.root.Mkdir(staging, 0o700); err != nil {
		return Saved{}, fmt.Errorf("uploads: %w", err)
	}
	size, err := s.write(path.Join(staging, saved.Name), body, track)
	if err == nil {
		err = s.root.Rename(staging, saved.Token)
	}
	if err != nil {
		_ = s.root.RemoveAll(staging)
		return Saved{}, err
	}
	saved.Size = size
	return saved, nil
}

func (s *Store) write(name string, body io.Reader, track func(*os.File)) (int64, error) {
	file, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, fmt.Errorf("uploads: %w", err)
	}
	if track != nil {
		track(file)
	}
	size, err := io.Copy(file, io.LimitReader(body, s.limit+1))
	if err == nil {
		err = file.Sync()
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	switch {
	case err != nil:
		return 0, fmt.Errorf("uploads: %w", err)
	case size > s.limit:
		return 0, ErrTooLarge
	case size == 0:
		return 0, ErrEmpty
	}
	return size, nil
}

func (s *Store) Open(token, name string) (File, error) {
	if s.limit == 0 {
		return File{}, ErrOff
	}
	if !validToken(token) || name == "" || name != CleanName(name) {
		return File{}, ErrNotFound
	}
	file, err := s.root.Open(path.Join(token, name))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return File{}, ErrNotFound
		}
		return File{}, fmt.Errorf("uploads: %w", err)
	}
	opened, err := describe(file, name)
	if err != nil {
		_ = file.Close()
		return File{}, err
	}
	return opened, nil
}

func describe(file *os.File, name string) (File, error) {
	info, err := file.Stat()
	if err != nil {
		return File{}, fmt.Errorf("uploads: %w", err)
	}
	if !info.Mode().IsRegular() {
		return File{}, ErrNotFound
	}
	head := make([]byte, sniffLength)
	read, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("uploads: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return File{}, fmt.Errorf("uploads: %w", err)
	}
	kind, inline := typeOf(name, head[:read])
	return File{ReadSeekCloser: file, Name: name, Type: kind, Inline: inline, Modified: info.ModTime()}, nil
}

func validToken(token string) bool {
	if len(token) != tokenLength {
		return false
	}
	for _, letter := range token {
		if (letter < 'a' || letter > 'z') && (letter < '2' || letter > '7') {
			return false
		}
	}
	return true
}

func typeOf(name string, head []byte) (string, bool) {
	kind, params, err := mime.ParseMediaType(http.DetectContentType(head))
	switch {
	case err != nil:
	case strings.HasPrefix(kind, "text/"):
		return mime.FormatMediaType(plainText, map[string]string{"charset": cmp.Or(params["charset"], "utf-8")}), true
	case shown[kind]:
		return kind, true
	case kind == unknownType:
		if known := named[strings.ToLower(path.Ext(name))]; known != "" {
			return known, true
		}
	}
	return unknownType, false
}

func CleanName(name string) string {
	if cut := strings.LastIndexAny(name, `/\`); cut >= 0 {
		name = name[cut+1:]
	}
	var kept strings.Builder
	gap := false
	for _, letter := range name {
		if !nameLetter(letter) {
			gap = true
			continue
		}
		if gap && kept.Len() > 0 {
			kept.WriteByte('-')
		}
		gap = false
		kept.WriteRune(letter)
	}
	cleaned := strings.TrimRight(strings.TrimLeft(kept.String(), ".-"), ".")
	extension := path.Ext(cleaned)
	if len(extension) > maxExtension {
		extension = ""
	}
	stem := strings.TrimSuffix(cleaned, extension)
	for len(stem) > maxNameLength-len(extension) {
		_, last := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-last]
	}
	if extension == "" {
		stem = strings.TrimRight(stem, ".")
	}
	return cmp.Or(stem, unnamed) + extension
}

func nameLetter(letter rune) bool {
	return unicode.IsLetter(letter) || unicode.IsNumber(letter) || unicode.IsMark(letter) || strings.ContainsRune("._-", letter)
}
