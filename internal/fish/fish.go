package fish

import (
	"bytes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/blowfish" //nolint:staticcheck // SA1019: FiSH is Blowfish on the wire, other IRC clients read nothing else
)

const (
	MaxKey = 56

	ecbPrefix = "+OK "
	cbcMark   = "*"
	alphabet  = "./0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	block     = blowfish.BlockSize
	half      = 6
	group     = 2 * half
)

var (
	ErrKey     = errors.New("a Blowfish key is 1 to 56 bytes long")
	ErrGarbled = errors.New("the text does not decrypt with this key")

	prefixes = [...]string{ecbPrefix, "mcps "}
	sextets  = func() (table [256]int8) {
		for at := range table {
			table[at] = -1
		}
		for value, char := range []byte(alphabet) {
			table[char] = int8(value)
		}
		return table
	}()
	formatting = [256]bool{0x01: true, 0x02: true, 0x03: true, 0x04: true, '\t': true, 0x0f: true, 0x11: true, 0x16: true, 0x1d: true, 0x1e: true, 0x1f: true}
)

type Cipher struct {
	block *blowfish.Cipher
	cbc   bool
}

func New(secret string, cbc bool) (*Cipher, error) {
	if cbc && len(secret) > MaxKey {
		secret = secret[:MaxKey]
	}
	if secret == "" || len(secret) > MaxKey {
		return nil, ErrKey
	}
	made, err := blowfish.NewCipher([]byte(secret))
	if err != nil {
		return nil, ErrKey
	}
	return &Cipher{block: made, cbc: cbc}, nil
}

func (c *Cipher) CBC() bool {
	return c.cbc
}

func (c *Cipher) Fits(budget int) int {
	if c.cbc {
		raw := (budget - len(ecbPrefix+cbcMark)) / 4 * 3
		return max(raw/block-1, 0) * block
	}
	return max((budget-len(ecbPrefix))/group, 0) * block
}

func (c *Cipher) Seal(text string) (string, error) {
	var salt [block]byte
	if c.cbc {
		if _, err := rand.Read(salt[:]); err != nil {
			return "", err
		}
	}
	return c.seal(text, salt), nil
}

func (c *Cipher) seal(text string, salt [block]byte) string {
	padded := (len(text) + block - 1) / block * block
	if !c.cbc {
		data := make([]byte, padded)
		copy(data, text)
		sealed := make([]byte, 0, len(ecbPrefix)+padded/block*group)
		sealed = append(sealed, ecbPrefix...)
		for at := 0; at < padded; at += block {
			c.block.Encrypt(data[at:at+block], data[at:at+block])
			sealed = appendWord(sealed, binary.BigEndian.Uint32(data[at+block/2:]))
			sealed = appendWord(sealed, binary.BigEndian.Uint32(data[at:]))
		}
		return string(sealed)
	}
	c.block.Encrypt(salt[:], salt[:])
	data := make([]byte, block+padded)
	copy(data, salt[:])
	copy(data[block:], text)
	cipher.NewCBCEncrypter(c.block, salt[:]).CryptBlocks(data[block:], data[block:])
	return ecbPrefix + cbcMark + base64.StdEncoding.EncodeToString(data)
}

func appendWord(sealed []byte, word uint32) []byte {
	for range half {
		sealed = append(sealed, alphabet[word&63])
		word >>= 6
	}
	return sealed
}

func word(text string) (uint32, bool) {
	var value uint32
	for at := range half {
		sextet := sextets[text[at]]
		if sextet < 0 {
			return 0, false
		}
		value |= uint32(sextet) << (6 * at)
	}
	return value, true
}

func token(text string) (string, bool) {
	for _, prefix := range prefixes {
		if after, ok := strings.CutPrefix(text, prefix); ok {
			body := strings.TrimRight(after, " ")
			return body, body != "" && !strings.Contains(body, " ")
		}
	}
	return "", false
}

func standard(body string) int {
	for at := range len(body) {
		char := body[at]
		if (char < 'A' || char > 'Z') && (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '+' && char != '/' {
			return at
		}
	}
	return len(body)
}

func Sealed(text string) bool {
	body, found := token(text)
	if !found {
		return false
	}
	if chained, ok := strings.CutPrefix(body, cbcMark); ok {
		return standard(chained) >= base64.RawStdEncoding.EncodedLen(2*block)
	}
	if len(body) < group {
		return false
	}
	_, right := word(body)
	_, left := word(body[half:])
	return right && left
}

func (c *Cipher) Open(text string) (string, error) {
	body, found := token(text)
	if !found {
		return "", ErrGarbled
	}
	var plain []byte
	if chained, ok := strings.CutPrefix(body, cbcMark); ok {
		plain = c.openChained(chained)
	} else {
		plain = c.openBlocks(body)
	}
	opened, ok := readable(plain)
	if !ok {
		return "", ErrGarbled
	}
	return opened, nil
}

func (c *Cipher) openBlocks(body string) []byte {
	plain := make([]byte, 0, len(body)/group*block)
	var chunk [block]byte
	for ; len(body) >= group; body = body[group:] {
		right, ok := word(body)
		if !ok {
			break
		}
		left, ok := word(body[half:])
		if !ok {
			break
		}
		binary.BigEndian.PutUint32(chunk[:], left)
		binary.BigEndian.PutUint32(chunk[block/2:], right)
		c.block.Decrypt(chunk[:], chunk[:])
		plain = append(plain, chunk[:]...)
	}
	return plain
}

func (c *Cipher) openChained(body string) []byte {
	body = body[:standard(body)]
	if len(body)%4 == 1 {
		body = body[:len(body)-1]
	}
	data, err := base64.RawStdEncoding.DecodeString(body)
	if err != nil {
		return nil
	}
	data = data[:len(data)/block*block]
	if len(data) < 2*block {
		return nil
	}
	cipher.NewCBCDecrypter(c.block, data[:block]).CryptBlocks(data[block:], data[block:])
	return data[block:]
}

func Sealable(text string) bool {
	return legible(text)
}

func legible[T ~string | ~[]byte](text T) bool {
	for at := range len(text) {
		if char := text[at]; (char < ' ' || char == 0x7f) && !formatting[char] {
			return false
		}
	}
	return true
}

func readable(plain []byte) (string, bool) {
	text := bytes.TrimRight(plain, "\x00")
	if len(text) == 0 || !legible(text) {
		return "", false
	}
	if len(text) < len(plain) {
		return string(text), true
	}
	for cut := 0; cut < utf8.UTFMax-1 && len(text) > 0 && !utf8.RuneStart(text[0]); cut++ {
		text = text[1:]
	}
	for back := 1; back < utf8.UTFMax && back <= len(text); back++ {
		tail := text[len(text)-back:]
		if utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				text = text[:len(text)-back]
			}
			break
		}
	}
	if len(text) == 0 || !utf8.Valid(text) {
		return "", false
	}
	return string(text), true
}
